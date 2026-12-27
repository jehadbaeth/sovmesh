package engine

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// Whoever decides what an update is controls every device. So a release comes
// with a list of its files, signed with a key that only the project has. The
// program knows the public half. Where the files come from does not matter then.

// Both are fixed when the program is built. Tests build one with their own.
var (
	updateKeys = "tgZjH0EM0IQgeWMfq/jDOK8sLvxLL2dfRgX26scQcJw=" // public keys, separated by spaces. Two while one replaces the other
	updateFrom = "https://github.com/jehadbaeth/sovmesh/releases"
)

const (
	ReleaseList = "release.json"
	ReleaseSign = "release.json.sig"
	releaseWord = "sovmesh release 1\n" // so that a signature can never mean something else
	maxRelease  = 1 << 30
)

var stalled = time.Minute // a download without any new bytes for so long has ended

// Release is the list of one version.
type Release struct {
	Version string                 `json:"version"`
	Files   map[string]ReleaseFile `json:"files"`
}

type ReleaseFile struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

var (
	goodRelease = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	goodSum     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// SignRelease is for the project, see packaging/sign.
func SignRelease(key ed25519.PrivateKey, list []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, append([]byte(releaseWord), list...)))
}

// OpenRelease reads a list only if the project has signed it.
func OpenRelease(list []byte, signature string) (r Release, err error) {
	return openRelease(strings.Fields(updateKeys), list, signature)
}

func openRelease(keys []string, list []byte, signature string) (r Release, err error) {
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
	ok := false
	for _, k := range keys {
		pub, e := base64.StdEncoding.DecodeString(k)
		ok = ok || err == nil && e == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, append([]byte(releaseWord), list...), s)
	}
	if !ok {
		return r, errors.New("this update is not signed by the project, so it is not used")
	}
	if err := json.Unmarshal(list, &r); err != nil {
		return Release{}, err
	}
	if versionOf(r.Version) == nil {
		return Release{}, errors.New("the list of the update has no version")
	}
	for name, f := range r.Files {
		if !goodRelease.MatchString(name) || f.Size <= 0 || f.Size > maxRelease || !goodSum.MatchString(f.SHA256) {
			return Release{}, fmt.Errorf("the list of the update has a bad file %q", name)
		}
	}
	return r, nil
}

func getSmall(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "sovmesh")
	res, err := c.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10+1))
	if err == nil && len(b) > 64<<10 {
		err = errors.New("the answer is too long")
	}
	return b, err
}

// fetchRelease gets the list of a version, or of the newest one.
func fetchRelease(ctx context.Context, c *http.Client, version string) (r Release, err error) {
	at := updateFrom + "/latest/download/"
	if version != "" {
		at = updateFrom + "/download/v" + version + "/"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, err := getSmall(ctx, c, at+ReleaseList)
	if err != nil {
		return r, err
	}
	sign, err := getSmall(ctx, c, at+ReleaseSign)
	if err != nil {
		return r, err
	}
	if r, err = OpenRelease(list, string(sign)); err != nil {
		return r, err
	}
	if version != "" && r.Version != version { // an old list, signed long ago
		return Release{}, fmt.Errorf("asked for version %s and got %s", version, r.Version)
	}
	return r, nil
}

// fetchFile stores one file of a release. It is there only if it is the right one.
func (r Release) fetchFile(ctx context.Context, c *http.Client, name, to string, progress func(done, all int64)) (err error) {
	f, ok := r.Files[name]
	if !ok {
		return fmt.Errorf("version %s has no file %s", r.Version, name)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	late := time.AfterFunc(stalled, cancel)
	defer late.Stop()
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = errors.New("the download has stopped in the middle")
		}
	}()
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, updateFrom+"/download/v"+r.Version+"/"+name, nil)
	if err != nil {
		return err
	}
	q.Header.Set("User-Agent", "sovmesh")
	res, err := c.Do(q)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", res.Status)
	}
	_ = os.Remove(to)
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(to)
		}
	}()
	sum, done := sha256.New(), int64(0)
	buf := make([]byte, 256<<10)
	in := io.LimitReader(res.Body, f.Size+1)
	for err == nil {
		var n int
		n, err = in.Read(buf)
		if n > 0 {
			late.Reset(stalled)
		}
		sum.Write(buf[:n])
		if _, e := out.Write(buf[:n]); e != nil {
			err = e
		}
		done += int64(n)
		if progress != nil {
			progress(done, f.Size)
		}
	}
	if err == io.EOF {
		err = nil
	}
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	if done != f.Size || hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%s is not the file that the project has signed", name)
	}
	return nil
}

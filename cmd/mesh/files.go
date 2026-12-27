package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
	"golang.org/x/term"
)

// stream is a request without a time limit, for long bodies.
func stream(ctx context.Context, socket, method, path string, body io.Reader) (*http.Response, error) {
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	r, err := http.NewRequestWithContext(ctx, method, "http://mesh"+path, body)
	if err != nil {
		return nil, err
	}
	r.Header.Set(engine.TicketHeader, engine.Ticket(socket))
	res, err := c.Do(r)
	if err != nil {
		return nil, fmt.Errorf("the mesh service does not answer, is it installed? (%w)", err)
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1000))
		return nil, errors.New(strings.TrimSpace(string(b)))
	}
	return res, nil
}

func sendQuery(q engine.Sending, offset int64) string {
	return "/send?" + url.Values{"to": {q.To}, "name": {q.Name}, "size": {strconv.FormatInt(q.Size, 10)}, "mtime": {strconv.FormatInt(q.MTime, 10)}, "offset": {strconv.FormatInt(offset, 10)}}.Encode()
}

type meter struct {
	io.Reader
	at, size int64
	start    time.Time
	from     int64
	shown    time.Time
	show     bool
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.Reader.Read(p)
	m.at += int64(n)
	if m.show && (time.Since(m.shown) > 200*time.Millisecond || m.at == m.size) {
		m.shown = time.Now()
		fmt.Fprintf(os.Stderr, "\r  %3d %%  %.1f MB/s   ", m.at*100/max(1, m.size), float64(m.at-m.from)/1e6/max(0.001, time.Since(m.start).Seconds()))
	}
	return n, err
}

func sendFiles(socket, to string, paths []string) error {
	for _, p := range paths {
		i, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !i.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file. A folder can be packed first, for example with tar", p)
		}
		q := engine.Sending{To: to, Name: filepath.Base(p), Size: i.Size(), MTime: i.ModTime().Unix()}
		fmt.Printf("%s, %.1f MB, to %s\n", q.Name, float64(q.Size)/1e6, to)
		show := term.IsTerminal(int(os.Stderr.Fd()))
		err = engine.RetrySend(context.Background(), q, func(offset int64) (io.ReadCloser, error) {
			f, err := os.Open(p)
			if err == nil {
				_, err = f.Seek(offset, io.SeekStart)
			}
			if offset > 0 {
				fmt.Printf("  going on after %.1f MB\n", float64(offset)/1e6)
			}
			return f, err
		}, func(q engine.Sending) (int64, error) {
			out, err := ask(socket, "GET", sendQuery(q, 0), "")
			if err != nil {
				return 0, err
			}
			return strconv.ParseInt(out, 10, 64)
		}, func(offset int64, r io.Reader) error {
			res, err := stream(context.Background(), socket, "POST", sendQuery(q, offset), &meter{Reader: r, at: offset, from: offset, size: q.Size, start: time.Now(), show: show})
			if show {
				fmt.Fprintln(os.Stderr)
			}
			if err == nil {
				res.Body.Close()
			}
			return err
		})
		if err != nil {
			return err
		}
		fmt.Println("  sent")
	}
	return nil
}

func listFiles(socket string) (all []engine.File, err error) {
	out, err := ask(socket, "GET", "/files", "")
	if err == nil {
		err = json.Unmarshal([]byte(out), &all)
	}
	return
}

// newFile never replaces a file: photo.jpg, photo (1).jpg and so on.
func newFile(dir, name string) (*os.File, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		f, err := os.OpenFile(filepath.Join(dir, n), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if !os.IsExist(err) || i == 1000 {
			return f, err
		}
	}
}

func getFiles(socket, dir string, names []string, keep bool) error {
	all, err := listFiles(socket)
	if err != nil {
		return err
	}
	n := 0
	for _, x := range all {
		wanted := len(names) == 0
		for _, w := range names {
			wanted = wanted || w == x.Name || w == x.ID
		}
		if !x.In || x.State != "done" || !wanted {
			continue
		}
		res, err := stream(context.Background(), socket, "GET", "/files/"+x.ID, nil)
		if err != nil {
			return err
		}
		f, err := newFile(dir, x.Name)
		if err != nil {
			res.Body.Close()
			return err
		}
		c, err := io.Copy(f, res.Body)
		res.Body.Close()
		if err = errors.Join(err, f.Sync(), f.Close()); err == nil && c != x.Size {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			_ = os.Remove(f.Name())
			return err
		}
		fmt.Printf("%s, from %s\n", f.Name(), x.Peer)
		if n++; !keep {
			if _, err := ask(socket, "DELETE", "/files/"+x.ID, ""); err != nil {
				return err
			}
		}
	}
	if n == 0 {
		return errors.New("there is no such file")
	}
	return nil
}

func printFiles(all []engine.File) {
	if len(all) == 0 {
		fmt.Println("No files. Send one with: mesh send NAME FILE")
	}
	for _, x := range all {
		way := "to  "
		if x.In {
			way = "from"
		}
		state := x.State
		if x.State != "done" {
			state += fmt.Sprintf(", %d %%", x.Done*100/max(1, x.Size))
		}
		fmt.Printf("  %-30s %9.1f MB  %s %-14s %s %s\n", x.Name, float64(x.Size)/1e6, way, x.Peer, cmp.Or(state, "?"), x.Error)
	}
}

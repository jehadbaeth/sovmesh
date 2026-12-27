package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Files go straight from one device to the other, over the same path as
// everything else. They use a built-in TCP stack on a few ports of the mesh
// address, so no firewall rule of the system is needed and none can stop them.
//
// The receiver keeps them in the folder of the service, because the service has
// no right to write anywhere else. The app of the person takes them out.
//
// A file that was interrupted goes on where it stopped: the sender first asks
// how much is there. Name, size and time of the file identify it.

const (
	canFiles   = "files"
	ownPort    = 28700 // of the service
	ownPortTo  = 29699 // for connections that the service makes
	filesDir   = "files"
	keepFree   = 500 << 20 // so that a file never fills the disk
	maxWaiting = 1000      // files that have not come completely
	stallAfter = time.Minute
	partFor    = 7 * 24 * time.Hour // an unfinished file is deleted after this
)

// ownTraffic tells whether a packet is for the service. Other programs may use the
// same port numbers for their connections, so both ends count.
func ownTraffic(p []byte) bool {
	if p[9] != 6 {
		return false
	}
	src, dst, ok := portsOf(p)
	return ok && (dst == ownPort || src == ownPort && dst > ownPort && dst <= ownPortTo)
}

// fromSystem finds packets with which a program on this computer goes past the
// service, and so past the question who may send files.
func fromSystem(p []byte) bool {
	_, dst, ok := portsOf(p)
	return ok && p[9] == 6 && dst == ownPort
}

// harmless makes a text of another device harmless for a terminal.
func harmless(b []byte) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(string(b), "?")))
}

// File is one file that comes in or goes out.
type File struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Done  int64  `json:"done"`
	Peer  string `json:"peer"` // name of the other device
	In    bool   `json:"in"`
	State string `json:"state"` // running, waiting, done or failed
	Error string `json:"error,omitempty"`
	Time  int64  `json:"time"` // of the last change, Unix seconds
}

type files struct {
	dir string
	mu  sync.Mutex
	all map[string]*File
	at  map[string]*atomic.Int64 // bytes of those that run
	nr  atomic.Uint64            // goes up with every change
	got func()                   // tells an app that a file has arrived
}

var hexID = func(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 16
}

func openFiles(dir string, got func()) *files {
	f := &files{dir: filepath.Join(dir, filesDir), all: map[string]*File{}, at: map[string]*atomic.Int64{}, got: got}
	es, _ := os.ReadDir(f.dir)
	for _, e := range es {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !hexID(id) {
			continue
		}
		var x File
		b, err := os.ReadFile(filepath.Join(f.dir, e.Name()))
		if err != nil || json.Unmarshal(b, &x) != nil || x.ID != id {
			continue
		}
		i, err := os.Stat(f.path(id))
		if err != nil || x.State != "done" && time.Since(i.ModTime()) > partFor {
			f.erase(id)
			continue
		}
		if x.Done = i.Size(); x.State != "done" {
			x.State = "waiting"
		}
		f.all[id] = &x
	}
	return f
}

func (f *files) path(id string) string { return filepath.Join(f.dir, id) }

func (f *files) erase(id string) {
	_ = os.Remove(f.path(id))
	_ = os.Remove(f.path(id) + ".json")
}

// list returns copies, newest first.
func (f *files) list() []File {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []File{}
	for id, x := range f.all {
		c := *x
		if n := f.at[id]; n != nil {
			c.Done = n.Load()
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b File) int { return cmp.Or(cmp.Compare(b.Time, a.Time), cmp.Compare(a.Name, b.Name)) })
	return out
}

func (f *files) change(id string, how func(x *File)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.all[id]; x != nil {
		how(x)
		x.Time = time.Now().Unix()
	}
	f.nr.Add(1)
}

// goodFileName makes a name that is harmless on every system.
func goodFileName(s string) string {
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(s, "_"))
	s = strings.Trim(s, " .")
	for len(s) > 180 { // keep the end, it tells the kind of the file
		_, n := utf8.DecodeRuneInString(s)
		s = s[n:]
	}
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, base) || len(base) == 4 && (base[:3] == "COM" || base[:3] == "LPT") {
		s = "_" + s
	}
	return cmp.Or(s, "file")
}

func fileID(from byte, name string, size, mtime int64) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%d\n%d\n%d\n%s", from, size, mtime, name))
	return hex.EncodeToString(h[:16])
}

// --- the receiver

// serveOwn answers other devices on the built-in stack.
func (f *files) handler(name func(id byte) string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		a, err := netip.ParseAddr(host)
		q := r.URL.Query()
		size, e1 := strconv.ParseInt(q.Get("size"), 10, 64)
		mtime, e2 := strconv.ParseInt(q.Get("mtime"), 10, 64)
		if err != nil || !a.Is4() || e1 != nil || e2 != nil || size < 0 || len(q.Get("name")) > 1000 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		from := a.As4()[3] // WireGuard and the hub have checked it
		x := File{ID: fileID(from, q.Get("name"), size, mtime), Name: goodFileName(q.Get("name")), Size: size, Peer: name(from), In: true, State: "running"}
		switch r.Method {
		case http.MethodGet: // how much is there?
			have, err := f.prepare(x)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInsufficientStorage)
				return
			}
			fmt.Fprint(w, have)
		case http.MethodPost:
			offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
			if err == nil {
				err = f.receive(w, r, x, offset)
			}
			if err != nil {
				log.Printf("a file from %s has stopped: %v", x.Peer, err)
				http.Error(w, err.Error(), http.StatusConflict)
			}
		}
	})
	return mux
}

func (f *files) prepare(x File) (int64, error) {
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return 0, err
	}
	have := int64(0)
	if i, err := os.Stat(f.path(x.ID)); err == nil {
		have = i.Size()
	}
	if free, err := freeSpace(f.dir); err == nil && x.Size-have > free-keepFree {
		return 0, fmt.Errorf("there is not enough space on the other device for %s", x.Name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if old := f.all[x.ID]; old != nil && old.State == "done" {
		return x.Size, nil // it was sent twice and is still here
	}
	if f.at[x.ID] == nil {
		if n := 0; f.all[x.ID] == nil {
			for _, o := range f.all {
				if o.In && o.State != "done" {
					n++
				}
			}
			if n >= maxWaiting {
				return 0, errors.New("too many files are waiting there")
			}
		}
		x.State, x.Done, x.Time = "waiting", have, time.Now().Unix()
		if err := writeFile(f.path(x.ID)+".json", x); err != nil {
			return 0, err
		}
		f.all[x.ID] = &x
		f.nr.Add(1)
	}
	return have, nil
}

func (f *files) receive(w http.ResponseWriter, r *http.Request, x File, offset int64) error {
	f.mu.Lock()
	old := f.all[x.ID]
	switch {
	case old == nil:
		f.mu.Unlock()
		return errors.New("please ask first")
	case old.State == "done":
		f.mu.Unlock()
		return nil
	case f.at[x.ID] != nil:
		f.mu.Unlock()
		return errors.New("this file is already on its way")
	}
	n := &atomic.Int64{}
	n.Store(offset)
	f.at[x.ID] = n
	old.State, old.Error = "running", ""
	f.mu.Unlock()
	f.nr.Add(1)
	start := time.Now()
	err := func() error {
		out, err := os.OpenFile(f.path(x.ID), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer out.Close()
		if end, err := out.Seek(0, io.SeekEnd); err != nil || end != offset {
			return errors.New("this is not the place where it stopped")
		}
		buf, c := make([]byte, 256<<10), http.NewResponseController(w)
		in := io.LimitReader(r.Body, x.Size-offset)
		for left := int64(0); ; {
			if left <= 0 { // others write to the disk too, also other files at the same time
				if free, err := freeSpace(f.dir); err == nil && free < keepFree {
					return errors.New("the disk of the other device is full")
				}
				left = 16 << 20
			}
			_ = c.SetReadDeadline(time.Now().Add(stallAfter))
			k, err := in.Read(buf)
			if _, e := out.Write(buf[:k]); e != nil {
				return e
			}
			n.Add(int64(k))
			left -= int64(k)
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
		}
		if n.Load() != x.Size {
			return io.ErrUnexpectedEOF
		}
		return out.Sync()
	}()
	f.mu.Lock()
	delete(f.at, x.ID)
	old.Done, old.Time = n.Load(), time.Now().Unix()
	if old.State = "waiting"; err == nil {
		old.State = "done"
		err = writeFile(f.path(x.ID)+".json", old)
	}
	f.mu.Unlock()
	f.nr.Add(1)
	detail("files", "from %s: %d of %d bytes, from %d, %s, error: %v", x.Peer, n.Load(), x.Size, offset, time.Since(start).Round(time.Millisecond), err)
	if err == nil && f.got != nil {
		f.got()
	}
	return err
}

// take hands a finished file to its owner. forget deletes any.
func (f *files) take(id string) (*os.File, File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.all[id]
	if x == nil || !x.In || x.State != "done" {
		return nil, File{}, errors.New("this file is not here")
	}
	h, err := os.Open(f.path(id))
	return h, *x, err
}

func (f *files) forget(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all[id] == nil {
		return errors.New("this file is not here")
	}
	if f.at[id] != nil {
		return errors.New("this file is still on its way")
	}
	if f.all[id].In {
		f.erase(id)
	}
	delete(f.all, id)
	f.nr.Add(1)
	return nil
}

// --- the sender

// Sending is what a sender knows about its file.
type Sending struct {
	To    string
	Name  string
	Size  int64
	MTime int64
}

func (s Sending) query(offset int64) string {
	return url.Values{"name": {s.Name}, "size": {strconv.FormatInt(s.Size, 10)}, "mtime": {strconv.FormatInt(s.MTime, 10)}, "offset": {strconv.FormatInt(offset, 10)}}.Encode()
}

var errOldReceiver = errors.New("the other device needs a newer version of sovmesh for files")

func (d *daemon) fileClient(to string) (*http.Client, string, byte, *station, error) {
	id, s, err := d.find(to)
	if err != nil {
		return nil, "", 0, nil, err
	}
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return s.own.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(MeshIP(id), ownPort))
	}}}
	return c, fmt.Sprintf("http://%s:%d/file?", MeshIP(id), ownPort), id, s, nil
}

// sendOffset asks how much of a file the other device has already.
func (d *daemon) sendOffset(q Sending) (int64, error) {
	c, base, _, _, err := d.fileClient(q.To)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, base+q.query(0), nil)
	if err != nil {
		return 0, err
	}
	res, err := c.Do(r)
	if err != nil {
		detail("files", "to %s: %v", q.To, err)
		if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "refused") {
			return 0, fmt.Errorf("%s does not answer. It is off, not reachable, or needs a newer version of sovmesh", q.To)
		}
		return 0, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	if res.StatusCode != http.StatusOK {
		return 0, errors.New(harmless(b))
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || n < 0 || n > q.Size {
		return 0, errors.New("the other device gave a strange answer")
	}
	return n, nil
}

type watched struct {
	io.Reader
	n    *atomic.Int64
	last *atomic.Int64
}

func (w watched) Read(p []byte) (int, error) {
	n, err := w.Reader.Read(p)
	w.n.Add(int64(n))
	w.last.Store(time.Now().UnixNano())
	return n, err
}

// send passes the rest of a file on, from offset. Afterwards the caller may ask
// again for the offset and go on.
func (d *daemon) send(ctx context.Context, q Sending, offset int64, body io.Reader) error {
	c, base, to, s, err := d.fileClient(q.To)
	if err != nil {
		return err
	}
	f := d.files()
	id := "out-" + fileID(to, q.Name, q.Size, q.MTime)
	n, last := &atomic.Int64{}, &atomic.Int64{}
	n.Store(offset)
	last.Store(time.Now().UnixNano())
	f.mu.Lock()
	if f.at[id] != nil {
		f.mu.Unlock()
		return errors.New("this file is already on its way")
	}
	f.at[id] = n
	f.all[id] = &File{ID: id, Name: goodFileName(q.Name), Size: q.Size, Done: offset, Peer: q.To, State: "running", Time: time.Now().Unix()}
	f.mu.Unlock()
	f.nr.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // a path that has died without a word
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.done:
				cancel()
			case <-time.After(5 * time.Second):
				if time.Since(time.Unix(0, last.Load())) > stallAfter {
					cancel()
				}
			}
		}
	}()
	start := time.Now()
	err = func() error {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, base+q.query(offset), watched{io.LimitReader(body, q.Size-offset), n, last})
		if err != nil {
			return err
		}
		if r.ContentLength = q.Size - offset; r.ContentLength == 0 {
			r.Body = http.NoBody
		}
		res, err := c.Do(r)
		if err != nil {
			return errors.New("the connection has broken, please send it again. It goes on where it stopped")
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		if res.StatusCode == http.StatusNotFound {
			return errOldReceiver
		}
		if res.StatusCode != http.StatusOK {
			return errors.New(harmless(b))
		}
		return nil
	}()
	f.mu.Lock()
	delete(f.at, id)
	f.mu.Unlock()
	f.change(id, func(x *File) {
		if x.Done, x.State = n.Load(), "done"; err != nil {
			x.State, x.Error = "failed", err.Error()
		}
	})
	sent, t := n.Load()-offset, time.Since(start)
	detail("files", "to %s: %d bytes from %d in %s, %.1f Mbit/s, error: %v", q.To, sent, offset, t.Round(time.Millisecond), float64(sent)*8/1e6/t.Seconds(), err)
	return err
}

// SendAll sends a whole file and goes on after interruptions. open returns the
// file from an offset.
func (c *Client) SendAll(ctx context.Context, q Sending, open func(offset int64) (io.ReadCloser, error)) error {
	return sendAll(ctx, q, open, c.d.sendOffset, func(o int64, r io.Reader) error { return c.d.send(ctx, q, o, r) })
}

// RetrySend is the same for a program that talks to the service.
func RetrySend(ctx context.Context, q Sending, open func(offset int64) (io.ReadCloser, error), offset func(Sending) (int64, error), send func(int64, io.Reader) error) error {
	return sendAll(ctx, q, open, offset, send)
}

func sendAll(ctx context.Context, q Sending, open func(offset int64) (io.ReadCloser, error), offset func(Sending) (int64, error), send func(int64, io.Reader) error) error {
	at := int64(-1)
	for fails := 0; ; {
		o, err := offset(q)
		if err == nil {
			if o > at { // it moves, so it is worth going on
				at, fails = o, 0
			}
			var r io.ReadCloser
			if r, err = open(o); err != nil {
				return err
			}
			err = send(o, r)
			r.Close()
			if err == nil {
				return nil
			}
		}
		if fails++; fails >= 4 || ctx.Err() != nil || errors.Is(err, errOldReceiver) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(fails) * 2 * time.Second):
		}
	}
}

// --- what the service offers to programs on this computer

func (d *daemon) files() *files {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.box == nil {
		d.box = openFiles(d.dir, d.sys.Got)
	}
	return d.box
}

func (d *daemon) serveFiles(mux *http.ServeMux) {
	handle := func(path string, f func(w http.ResponseWriter, r *http.Request) error) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !d.permitted(r) {
				http.Error(w, needsRoot, http.StatusForbidden)
				return
			}
			if err := f(w, r); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
			}
		})
	}
	sending := func(r *http.Request) (Sending, int64, error) {
		q := r.URL.Query()
		size, e1 := strconv.ParseInt(q.Get("size"), 10, 64)
		mtime, e2 := strconv.ParseInt(q.Get("mtime"), 10, 64)
		offset, e3 := strconv.ParseInt(cmp.Or(q.Get("offset"), "0"), 10, 64)
		if errors.Join(e1, e2, e3) != nil || size < 0 || offset < 0 || offset > size {
			return Sending{}, 0, errors.New("bad request")
		}
		return Sending{To: q.Get("to"), Name: q.Get("name"), Size: size, MTime: mtime}, offset, nil
	}
	handle("GET /files", func(w http.ResponseWriter, r *http.Request) error { return json.NewEncoder(w).Encode(d.files().list()) })
	handle("GET /send", func(w http.ResponseWriter, r *http.Request) error {
		q, _, err := sending(r)
		if err != nil {
			return err
		}
		n, err := d.sendOffset(q)
		if err == nil {
			fmt.Fprint(w, n)
		}
		return err
	})
	handle("POST /send", func(w http.ResponseWriter, r *http.Request) error {
		q, offset, err := sending(r)
		if err != nil {
			return err
		}
		return d.send(r.Context(), q, offset, r.Body)
	})
	handle("GET /files/{id}", func(w http.ResponseWriter, r *http.Request) error {
		f, x, err := d.files().take(r.PathValue("id"))
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Length", strconv.FormatInt(x.Size, 10))
		_, _ = io.Copy(w, f)
		return nil
	})
	handle("DELETE /files/{id}", func(w http.ResponseWriter, r *http.Request) error { return d.files().forget(r.PathValue("id")) })
}

// serveOwn starts what this device offers to the others on its built-in stack.
func (d *daemon) serveOwn(s *station, name func(id byte) string) {
	l, err := s.own.ListenTCPAddrPort(netip.AddrPortFrom(MeshIP(s.id), ownPort))
	if err != nil {
		log.Print("files cannot be received: ", err)
		return
	}
	mux := d.files().handler(name)
	mux.HandleFunc("GET /icon", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		a, err := netip.ParseAddr(host)
		port, bad := strconv.ParseUint(r.URL.Query().Get("port"), 10, 16)
		if err != nil || !a.Is4() || bad != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		b := d.ownIcon(a.As4()[3], uint16(port))
		if b == nil {
			http.Error(w, "there is no picture", http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 20 * time.Second}
	go func() { <-s.done; srv.Close() }()
	go func() { _ = srv.Serve(l) }()
}

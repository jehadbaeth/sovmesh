package engine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// The local socket of Windows tells only the number of the program at the other
// end, and Windows gives such numbers out again. A named pipe lets us act as the
// person at the other end for a moment, which answers the question for certain. So
// a program fetches a ticket from the pipe and shows it with its command. A ticket
// is good for one command.
//
// The name of the pipe is new at every start and lies next to the socket, where
// only we can write. So nobody can open a pipe with that name before us.

const (
	ticketSize = 32 // letters
	ticketFor  = 30 * time.Second
	pipeWait   = 2000 // ms, for a program that connects and then says nothing
	sqos       = windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION
	pipeRights = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;OW)(A;;0x12019b;;;BU)" // users read and write, but open no pipe of the same name
	nameRights = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;OW)(A;;FR;;;BU)"
)

var impersonate = windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateNamedPipeClient")

type ticket struct {
	who   caller
	until time.Time
}

type tickets struct {
	mu  sync.Mutex
	all map[string]ticket
}

func ticketFile(socket string) string { return socket + ".who" }

func newTicket() string {
	b := make([]byte, ticketSize/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func rights(text string) (*windows.SecurityAttributes, error) {
	sd, err := windows.SecurityDescriptorFromString(text)
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = 24
	return sa, nil
}

func openTickets(socket string) (*tickets, error) {
	t := &tickets{all: map[string]ticket{}}
	name := `\\.\pipe\sovmesh-` + newTicket()
	h, err := newPipe(name, windows.FILE_FLAG_FIRST_PIPE_INSTANCE)
	if err != nil {
		return nil, fmt.Errorf("pipe: %w", err)
	}
	sa, err := rights(nameRights)
	if err != nil {
		return nil, err
	}
	file := ticketFile(socket)
	_ = os.Remove(file)
	p, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return nil, err
	}
	f, err := windows.CreateFile(p, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	_, err = windows.Write(f, []byte(name))
	_ = windows.CloseHandle(f)
	if err != nil {
		return nil, err
	}
	go t.accept(name, h)
	for range 3 { // so that there is always a free one
		go t.accept(name, 0)
	}
	return t, nil
}

func newPipe(name string, flags uint32) (windows.Handle, error) {
	sa, err := rights(pipeRights)
	if err != nil {
		return 0, err
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	return windows.CreateNamedPipe(p, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED|flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, windows.PIPE_UNLIMITED_INSTANCES, 256, 256, 0, sa)
}

func (t *tickets) accept(name string, h windows.Handle) {
	for {
		if h == 0 {
			var err error
			if h, err = newPipe(name, 0); err != nil {
				log.Print("pipe: ", err)
				time.Sleep(time.Second)
				h = 0
				continue
			}
		}
		_, err := overlapped(h, windows.INFINITE, func(o *windows.Overlapped) error { return windows.ConnectNamedPipe(h, o) })
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			_ = windows.CloseHandle(h)
			time.Sleep(10 * time.Millisecond)
		} else {
			go t.give(h)
		}
		h = 0
	}
}

// overlapped waits for something that Windows does in the background.
func overlapped(h windows.Handle, ms uint32, start func(*windows.Overlapped) error) (n uint32, err error) {
	e, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(e)
	o := &windows.Overlapped{HEvent: e}
	if err := start(o); err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		return 0, err
	}
	if r, _ := windows.WaitForSingleObject(e, ms); r != windows.WAIT_OBJECT_0 {
		_ = windows.CancelIoEx(h, o)
	}
	err = windows.GetOverlappedResult(h, o, &n, true) // never before Windows has let go of o
	return n, err
}

// give answers one program.
func (t *tickets) give(h windows.Handle) {
	defer windows.CloseHandle(h)
	b := make([]byte, 1)
	read := func(o *windows.Overlapped) error { return windows.ReadFile(h, b, nil, o) }
	// Windows wants something to be read before it tells who has written it.
	if n, err := overlapped(h, pipeWait, read); err != nil || n != 1 {
		return
	}
	who, err := pipeCaller(h)
	if err != nil {
		log.Print("who is at the pipe: ", err)
		return
	}
	id := newTicket()
	t.mu.Lock()
	now := time.Now()
	for k, x := range t.all {
		if now.After(x.until) {
			delete(t.all, k)
		}
	}
	full := len(t.all) >= 10000
	if !full {
		t.all[id] = ticket{who, now.Add(ticketFor)}
	}
	t.mu.Unlock()
	if full {
		return
	}
	out := []byte(id)
	if _, err := overlapped(h, pipeWait, func(o *windows.Overlapped) error { return windows.WriteFile(h, out, nil, o) }); err == nil {
		_, _ = overlapped(h, pipeWait, read) // closing now would throw the answer away
	}
}

// pipeCaller is the person at the other end of the pipe.
func pipeCaller(h windows.Handle) (caller, error) {
	type result struct {
		who caller
		err error
	}
	c := make(chan result)
	// A thread of its own, which ends if it cannot become itself again.
	go func() {
		runtime.LockOSThread()
		if ok, _, err := impersonate.Call(uintptr(h)); ok == 0 {
			runtime.UnlockOSThread()
			c <- result{err: err}
			return
		}
		var t windows.Token
		err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, true, &t)
		if windows.RevertToSelf() == nil {
			runtime.UnlockOSThread()
		}
		if err != nil {
			c <- result{err: err}
			return
		}
		defer t.Close()
		who, err := tokenCaller(t)
		c <- result{who, err}
	}()
	r := <-c
	return r.who, r.err
}

// take gives back who has fetched the ticket, once.
func (t *tickets) take(id string) (caller, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	x, ok := t.all[id]
	delete(t.all, id)
	return x.who, ok && time.Now().Before(x.until)
}

// Ticket is what a command to the service behind this socket needs. It is empty for
// an older service, which does not ask for one.
func Ticket(socket string) string {
	name, err := os.ReadFile(ticketFile(socket))
	if err != nil {
		return ""
	}
	p, err := windows.UTF16PtrFromString(string(name))
	if err != nil {
		return ""
	}
	for range 40 {
		// The service may learn who we are, but not act as us.
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, sqos, 0)
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			time.Sleep(25 * time.Millisecond)
			continue
		}
		if err != nil {
			return ""
		}
		defer windows.CloseHandle(h)
		b := make([]byte, ticketSize)
		if _, err := windows.Write(h, []byte("?")); err != nil {
			return ""
		}
		for got := 0; got < len(b); {
			n, err := windows.Read(h, b[got:])
			if err != nil || n <= 0 {
				return ""
			}
			got += n
		}
		return string(b)
	}
	return ""
}

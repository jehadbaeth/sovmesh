package engine

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

func TestTickets(t *testing.T) {
	dir := must(os.MkdirTemp("", "m"))
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	if Ticket(socket) != "" {
		t.Error("a ticket without a service")
	}
	d := &daemon{dir: dir, tickets: must(openTickets(socket))}
	id := Ticket(socket)
	who, ok := d.tickets.take(id)
	if me := must(windows.GetCurrentProcessToken().GetTokenUser()); !ok || who.id != me.User.Sid.String() || !who.root {
		t.Fatalf("%q %+v %v", id, who, ok)
	}
	if _, ok := d.tickets.take(id); ok {
		t.Error("the ticket works twice")
	}
	l := must(net.Listen("unix", socket))
	defer l.Close()
	go d.serve(l)
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", socket) }}}
	ask := func(ticket string) int {
		r := must(http.NewRequest("GET", "http://mesh/log", nil))
		r.Header.Set(TicketHeader, ticket)
		res, err := c.Do(r)
		if err != nil {
			t.Error(err)
			return 0
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	// The socket alone knows that we are allowed to, but that is not certain enough.
	if ask("") != http.StatusForbidden || ask(strings.Repeat("0", ticketSize)) != http.StatusForbidden || ask(Ticket(socket)) != http.StatusOK {
		t.Error("the ticket does not decide")
	}
	// Many at once, and some that never say a word.
	name := must(windows.UTF16PtrFromString(string(must(os.ReadFile(ticketFile(socket))))))
	for range 20 {
		if h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
			defer windows.CloseHandle(h)
		}
	}
	var w sync.WaitGroup
	for range 50 {
		w.Go(func() {
			if ask(Ticket(socket)) != http.StatusOK {
				t.Error("refused in a crowd")
			}
		})
	}
	w.Wait()
}

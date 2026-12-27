//go:build !windows

package engine

// Elsewhere the socket itself tells for certain who is at the other end.
type tickets struct{}

func openTickets(string) (*tickets, error)  { return nil, nil }
func (*tickets) take(string) (caller, bool) { return caller{}, false }

// Ticket is only needed on Windows.
func Ticket(string) string { return "" }

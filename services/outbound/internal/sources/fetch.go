package sources

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	patience = 15 * time.Second
	mostRead = 2 << 20
)

// failure is a reason that is safe to log. It never holds an address or a reply.
type failure string

func (f failure) Error() string { return string(f) }

type fetcher struct {
	client *http.Client
	local  bool
}

// Guarded is the only way this service connects to the internet. It checks the address
// it really connects to, so a name that points inside our own network reaches nothing.
func Guarded(local bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		at, err := netip.ParseAddrPort(address)
		if err != nil || !local && !public(at.Addr()) {
			return failure("an address inside a private network")
		}
		return nil
	}}
	return &http.Transport{Proxy: nil, DialContext: dialer.DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: patience, MaxResponseHeaderBytes: 64 << 10, DisableKeepAlives: true}
}

// newFetcher keeps no cookies, says nothing about who asks, and follows no page to
// another place.
func newFetcher(local bool) *fetcher {
	f := &fetcher{local: local}
	f.client = &http.Client{Timeout: patience,
		Transport: Guarded(local),
		CheckRedirect: func(next *http.Request, before []*http.Request) error {
			if len(before) > 3 || next.URL.Scheme != before[0].URL.Scheme || next.URL.Host != before[0].URL.Host {
				return failure("sent on to another place")
			}
			next.Header.Del("Referer")
			return nil
		}}
	return f
}

var shared = netip.MustParsePrefix("100.64.0.0/10")

func public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !shared.Contains(a)
}

// may says whether an address of this kind can be asked at all. Plain http is for a
// stand-in only: on this computer, or in the "deps" namespace of the test cluster.
func (f *fetcher) may(u *url.URL) bool {
	if u.Scheme == "https" {
		return true
	}
	at, err := netip.ParseAddr(u.Hostname())
	return f.local && u.Scheme == "http" && (err == nil && at.IsLoopback() || strings.HasSuffix(u.Hostname(), ".deps"))
}

func (f *fetcher) get(ctx context.Context, method, address string, headers map[string]string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !f.may(u) {
		return nil, failure("an address that may not be asked")
	}
	request, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, failure("an address that may not be asked")
	}
	request.Header.Set("User-Agent", "legalAI")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	reply, err := f.client.Do(request)
	if err != nil {
		var known failure
		if errors.As(err, &known) {
			return nil, known
		}
		return nil, failure("no answer") // the error itself would name the address
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		return nil, failure("status " + strings.TrimSpace(http.StatusText(reply.StatusCode)))
	}
	raw, err := io.ReadAll(io.LimitReader(reply.Body, mostRead+1))
	if err != nil || len(raw) > mostRead {
		return nil, failure("a reply that is too long or was cut off")
	}
	return raw, nil
}

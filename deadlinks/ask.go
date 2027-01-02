package deadlinks

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	askWait      = 20 * time.Second
	connectWait  = 10 * time.Second
	maxRedirects = 10
	// userAgent says nothing about the user.
	userAgent = "Javert"
)

// verdict is what one try says about a link.
type verdict int

const (
	// fine means that something is there.
	fine verdict = iota
	// missing means that the other site says that there is nothing.
	missing
	// failing means that it did not work this time.
	failing
	// refused means that the other site does not answer programs, or that Javert
	// may not ask. That says nothing about the link.
	refused
)

// answer is the result of one try.
type answer struct {
	verdict verdict
	// reason says what went wrong, for the user.
	reason string
	// reached is true if another computer answered at all.
	reached bool
	// barred is true if nobody was asked, because Javert may not.
	barred bool
}

// asker asks other sites whether something is at a URL.
type asker struct {
	client *http.Client
}

// newAsker returns an asker. local lets it ask this computer and the network
// that it is in, which only a test may do.
func newAsker(local bool) *asker {
	dialer := &net.Dialer{Timeout: connectWait}
	if !local || !testing.Testing() {
		// This is called with the address that the name stands for, right before
		// the connection is made, for redirects too.
		dialer.Control = func(_, address string, _ syscall.RawConn) error { return checkPublic(address) }
	}
	transport := &http.Transport{
		// A proxy would make the connection out of sight.
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   connectWait,
		ResponseHeaderTimeout: askWait,
		DisableKeepAlives:     true,
	}
	return &asker{client: &http.Client{
		Transport: &oneAtATime{next: transport, hosts: map[string]*sync.Mutex{}},
		Timeout:   askWait,
		CheckRedirect: func(r *http.Request, before []*http.Request) error {
			// Other sites need not know where a link was found.
			r.Header.Del("Referer")
			if len(before) >= maxRedirects {
				return errors.New("it leads from one address to another without end")
			}
			return nil
		},
	}}
}

// PublicBrowser returns a client that asks nothing in the network that this
// computer is in, for an address that somebody else may have chosen.
func PublicBrowser(wait time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: connectWait, Control: func(_, address string, _ syscall.RawConn) error { return checkPublic(address) }}
	return &http.Client{Timeout: wait, Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: connectWait, DisableKeepAlives: true}}
}

// notPublic are networks that netip has no name for: those of providers,
// tests and protocols, and ways to write an IPv4 address in IPv6.
var notPublic = func() (networks []netip.Prefix) {
	for _, text := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "fec0::/10"} {
		networks = append(networks, netip.MustParsePrefix(text))
	}
	return networks
}()

// checkPublic refuses an address that is not on the public internet.
func checkPublic(address string) (err error) {
	at, err := netip.ParseAddrPort(address)
	if err != nil {
		return NewErr(ErrNotPublic, "address", address, err)
	}
	ip := at.Addr().Unmap().WithZone("")
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		slices.ContainsFunc(notPublic, func(network netip.Prefix) bool { return network.Contains(ip) }) {
		err = NewErr(ErrNotPublic, "address", address)
	}
	return err
}

// oneAtATime keeps requests to one host after each other.
type oneAtATime struct {
	next  http.RoundTripper
	mu    sync.Mutex
	hosts map[string]*sync.Mutex
}

func (o *oneAtATime) RoundTrip(r *http.Request) (*http.Response, error) {
	name := strings.ToLower(r.URL.Hostname())
	o.mu.Lock()
	host := o.hosts[name]
	if host == nil {
		host = &sync.Mutex{}
		o.hosts[name] = host
	}
	o.mu.Unlock()
	host.Lock()
	defer host.Unlock()
	return o.next.RoundTrip(r)
}

// ask tries a URL. Some servers do not know HEAD, or answer it wrongly, so only
// a good answer to that is taken.
func (a *asker) ask(ctx context.Context, link string) (got answer) {
	got = a.try(ctx, http.MethodHead, link)
	if got.verdict != fine && !got.barred && ctx.Err() == nil {
		got = a.try(ctx, http.MethodGet, link)
	}
	return got
}

func (a *asker) try(ctx context.Context, method, link string) (got answer) {
	r, err := http.NewRequestWithContext(ctx, method, link, nil)
	if err != nil {
		return answer{verdict: refused, reason: "it is not a URL that can be asked", barred: true}
	}
	r.Header.Set("User-Agent", userAgent)
	r.Header.Set("Accept", "*/*")
	response, err := a.client.Do(r)
	if err != nil {
		return failure(err)
	}
	// What is there does not matter, so the body is not read.
	_ = response.Body.Close()
	return judge(response.StatusCode)
}

func judge(status int) (got answer) {
	got = answer{reached: true, reason: strings.TrimSpace(strconv.Itoa(status) + " " + http.StatusText(status))}
	switch {
	case status < http.StatusBadRequest:
		got.verdict, got.reason = fine, ""
	case status == http.StatusNotFound, status == http.StatusGone:
		got.verdict = missing
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusTooManyRequests,
		status == http.StatusUnavailableForLegalReasons, status == http.StatusProxyAuthRequired, status == 999:
		// The last one is what some sites answer programs with.
		got.verdict = refused
	default:
		got.verdict = failing
	}
	return got
}

// failure says in plain words why a request got no answer.
func failure(err error) (got answer) {
	var name *net.DNSError
	var timeout net.Error
	var certificate *x509.CertificateInvalidError
	var host x509.HostnameError
	var authority x509.UnknownAuthorityError

	got = answer{verdict: failing, reason: "no connection could be made"}
	switch {
	case errors.Is(err, ErrNotPublic):
		got.verdict, got.reason, got.barred = refused, ErrNotPublic.Error(), true
	case errors.As(err, &name) && name.IsNotFound:
		got.reason = "there is no such site"
	case errors.As(err, &certificate), errors.As(err, &host), errors.As(err, &authority):
		got.reason, got.reached = "its certificate is not valid", true
	case errors.As(err, &timeout) && timeout.Timeout():
		got.reason = "it did not answer in time"
	case strings.Contains(err.Error(), "without end"):
		got.reason, got.reached = "it leads from one address to another without end", true
	}
	return got
}

package mail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Fetcher fetches the pictures a message has on the web. Its Fetch is a
// slate.ViewerOptions.Remote. The zero value is ready to use.
//
// Fetching a picture tells its server that the message was opened, when,
// and from which address. A host calls for it only where the user allows
// remote pictures. The Fetcher sends the server nothing else: no cookie and
// no address of a page. It refuses an address of this machine or of a
// private network, which a message could name to reach a device that
// trusts the machine. It connects directly and uses no proxy.
type Fetcher struct {
	// Timeout bounds one fetch. 0 means 15 seconds.
	Timeout time.Duration
	// MaxBytes is the largest picture fetched. 0 means 16 MB.
	MaxBytes int64
	// Private allows addresses of this machine and of private networks.
	Private bool

	once   sync.Once
	client *http.Client
}

// errPrivate is the error for an address a Fetcher does not connect to.
var errPrivate = errors.New("mail: the address is on this machine or a private network")

func (f *Fetcher) start() {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		// Control sees the address the name resolved to, for the first
		// request and for each one a redirect leads to.
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			ip := ap.Addr().Unmap()
			if !f.Private && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
				ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()) {
				return errPrivate
			}
			return nil
		},
	}
	f.client = &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
			MaxIdleConns:          8,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("mail: too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("mail: a redirect away from the web")
			}
			req.Header.Del("Referer") // the client adds the address it came from
			return nil
		},
	}
}

// Fetch returns the picture at an http or https address.
func (f *Fetcher) Fetch(ctx context.Context, address string) (mime string, data []byte, err error) {
	f.once.Do(f.start)
	if !strings.HasPrefix(address, "http://") && !strings.HasPrefix(address, "https://") {
		return "", nil, errors.New("mail: not an address on the web")
	}
	timeout, most := f.Timeout, f.MaxBytes
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if most <= 0 {
		most = 16 << 20
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; mail)")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("mail: %s", resp.Status)
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return "", nil, err
	}
	if int64(len(data)) > most {
		return "", nil, errors.New("mail: the picture is too large to fetch")
	}
	return resp.Header.Get("Content-Type"), data, nil
}

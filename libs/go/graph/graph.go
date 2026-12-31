// Package graph reads files from SharePoint and OneDrive for work, through Microsoft
// Graph. It only ever reads: it asks for a read-only permission and has no call that
// writes. An error says what happened and never holds an address, a key or a reply.
package graph

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Scopes is all legalAI asks a person for: who they are, to read the files they can
// open, and to be asked again later without a new sign-in.
const Scopes = "openid profile email offline_access https://graph.microsoft.com/Files.Read.All"

const (
	SignIn = "https://login.microsoftonline.com"
	Files  = "https://graph.microsoft.com/v1.0"

	// Any company's account. A personal Microsoft account is refused.
	AnyCompany = "organizations"

	mostReply = 4 << 20
	// MostFiles and mostFolders keep one link from filling a matter.
	MostFiles   = 500
	mostFolders = 200
)

var (
	ErrWaiting     = errors.New("graph: the person has not finished signing in")
	ErrDeclined    = errors.New("graph: the person declined")
	ErrExpired     = errors.New("graph: the code has expired")
	ErrSignedOut   = errors.New("graph: the person must sign in again")
	ErrNoAccess    = errors.New("graph: this account cannot open it, or it is gone")
	ErrNotALink    = errors.New("graph: not a link to SharePoint or OneDrive for work")
	ErrTooMany     = errors.New("graph: the folder holds too much")
	ErrNeedsSignIn = errors.New("graph: the link does not open without an account")
	ErrBusy        = errors.New("graph: no answer, or asked to wait")
)

// Client asks Microsoft. HTTP must follow no redirect by itself: each one is looked at
// here first.
type Client struct {
	HTTP          *http.Client
	SignIn, Files string // the two addresses above, or a stand-in's
	ID            string // legalAI's own registration with Microsoft; it is not a secret
	Local         bool   // a stand-in on this computer or in the test cluster is asked over plain http
}

type Code struct {
	Device  string // the secret half, which never leaves our services
	User    string // what the person types
	Address string // where they type it
	Life    time.Duration
	Pause   time.Duration // between two questions whether they are done
}

type Keys struct {
	Access, Refresh string
	Life            time.Duration
	Tenant          string   // whose account it is
	Addresses       []string // the account's own addresses, in small letters
}

type Item struct {
	Drive, ID, Name, Path, Page string // Path: the folders it is in, below the link. Page: where a person opens it.
	Bytes                       int64
	Malware                     bool
}

// Start asks for a one-time code. The person types it on Microsoft's own page, so no
// password ever passes through legalAI.
func (c *Client) Start(ctx context.Context, tenant string) (Code, error) {
	var reply struct {
		Device   string `json:"device_code"`
		User     string `json:"user_code"`
		Address  string `json:"verification_uri"`
		Life     int    `json:"expires_in"`
		Interval int    `json:"interval"`
	}
	if status, _, err := c.form(ctx, tenant+"/oauth2/v2.0/devicecode", url.Values{"client_id": {c.ID}, "scope": {Scopes}}, &reply); err != nil || status != http.StatusOK {
		return Code{}, ErrBusy
	}
	page, err := url.Parse(reply.Address)
	if err != nil || !c.plainOrSecure(page) || reply.Device == "" || reply.User == "" || reply.Life <= 0 {
		return Code{}, ErrBusy
	}
	return Code{Device: reply.Device, User: reply.User, Address: reply.Address, Life: time.Duration(reply.Life) * time.Second, Pause: time.Duration(max(reply.Interval, 1)) * time.Second}, nil
}

// Finish asks once whether the person is done.
func (c *Client) Finish(ctx context.Context, tenant, device string) (Keys, error) {
	return c.keys(ctx, tenant, url.Values{"client_id": {c.ID}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {device}})
}

// Renew trades the long-lived key for a fresh pair. The old one should be forgotten.
func (c *Client) Renew(ctx context.Context, tenant, refresh string) (Keys, error) {
	return c.keys(ctx, tenant, url.Values{"client_id": {c.ID}, "grant_type": {"refresh_token"}, "refresh_token": {refresh}, "scope": {Scopes}})
}

func (c *Client) keys(ctx context.Context, tenant string, ask url.Values) (Keys, error) {
	var reply struct {
		Access   string `json:"access_token"`
		Refresh  string `json:"refresh_token"`
		ID       string `json:"id_token"`
		Life     int    `json:"expires_in"`
		Problem  string `json:"error"`
		Interval int    `json:"interval"`
	}
	status, _, err := c.form(ctx, tenant+"/oauth2/v2.0/token", ask, &reply)
	if err != nil {
		return Keys{}, err
	}
	if status != http.StatusOK {
		switch reply.Problem {
		case "authorization_pending", "slow_down":
			return Keys{}, ErrWaiting
		case "authorization_declined", "access_denied":
			return Keys{}, ErrDeclined
		case "expired_token", "bad_verification_code":
			return Keys{}, ErrExpired
		case "invalid_grant", "interaction_required", "consent_required", "login_required":
			return Keys{}, ErrSignedOut
		}
		return Keys{}, ErrBusy
	}
	if reply.Access == "" || reply.Refresh == "" {
		return Keys{}, ErrBusy
	}
	out := Keys{Access: reply.Access, Refresh: reply.Refresh, Life: time.Duration(reply.Life) * time.Second}
	if reply.ID != "" {
		out.Tenant, out.Addresses, err = c.whose(reply.ID)
	}
	return out, err
}

// whose reads whose account it is. The statement comes straight from Microsoft over a
// checked connection, in answer to our own question, so its signature adds nothing.
func (c *Client) whose(statement string) (tenant string, addresses []string, err error) {
	parts := strings.Split(statement, ".")
	if len(parts) != 3 {
		return "", nil, ErrBusy
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var says struct {
		For    string `json:"aud"`
		Tenant string `json:"tid"`
		Name   string `json:"preferred_username"`
		Email  string `json:"email"`
	}
	if err != nil || json.Unmarshal(raw, &says) != nil || says.For != c.ID || says.Tenant == "" {
		return "", nil, ErrBusy
	}
	for _, a := range []string{says.Name, says.Email} {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			addresses = append(addresses, a)
		}
	}
	return strings.ToLower(says.Tenant), addresses, nil
}

type driveItem struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Size    int64            `json:"size"`
	Page    string           `json:"webUrl"`
	File    *json.RawMessage `json:"file"`
	Folder  *json.RawMessage `json:"folder"`
	Malware *json.RawMessage `json:"malware"`
	Parent  struct {
		Drive string `json:"driveId"`
	} `json:"parentReference"`
	Remote *driveItem `json:"remoteItem"`
}

const wanted = "$select=id,name,size,webUrl,file,folder,malware,parentReference,remoteItem"

// Look lists the files behind a link, as this account sees them. Without a Prefer
// header Microsoft gives the account no new access: it sees what it could open already.
func (c *Client) Look(ctx context.Context, access, link string) ([]Item, error) {
	at, err := c.Link(link)
	if err != nil {
		return nil, err
	}
	var top driveItem
	share := "u!" + base64.RawURLEncoding.EncodeToString([]byte(at.String()))
	if err := c.ask(ctx, access, c.Files+"/shares/"+share+"/driveItem?"+wanted, &top); err != nil {
		return nil, err
	}
	type folder struct{ drive, id, path string }
	var found []Item
	var open []folder
	take := func(x driveItem, drive, path string) error {
		if x.Remote != nil { // a shortcut to something in another place
			name := x.Name
			x = *x.Remote
			if name != "" {
				x.Name = name
			}
		}
		if x.Parent.Drive != "" {
			drive = x.Parent.Drive
		}
		switch {
		case x.ID == "" || drive == "":
			return ErrBusy
		case x.Folder != nil:
			if len(open) >= mostFolders {
				return ErrTooMany
			}
			open = append(open, folder{drive, x.ID, strings.TrimPrefix(path+"/"+x.Name, "/")})
		case x.File != nil:
			if len(found) >= MostFiles {
				return ErrTooMany
			}
			found = append(found, Item{Drive: drive, ID: x.ID, Name: x.Name, Path: path, Bytes: x.Size, Page: c.page(x.Page), Malware: x.Malware != nil})
		}
		return nil // a notebook is neither, and is left out
	}
	if err := take(top, "", ""); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := 0; i < len(open); i++ {
		in := open[i]
		if seen[in.drive+"/"+in.id] {
			continue // a shortcut that leads back
		}
		seen[in.drive+"/"+in.id] = true
		next := c.Files + "/drives/" + url.PathEscape(in.drive) + "/items/" + url.PathEscape(in.id) + "/children?" + wanted + "&$top=200"
		for pages := 0; next != ""; pages++ {
			var page struct {
				Value []driveItem `json:"value"`
				Next  string      `json:"@odata.nextLink"`
			}
			// The next page's address comes from the reply, and the key goes with it.
			if !strings.HasPrefix(next, c.Files+"/") {
				return nil, ErrBusy
			}
			if pages > MostFiles/200+mostFolders {
				return nil, ErrTooMany
			}
			if err := c.ask(ctx, access, next, &page); err != nil {
				return nil, err
			}
			for _, x := range page.Value {
				if err := take(x, in.drive, in.path); err != nil {
					return nil, err
				}
			}
			next = page.Next
		}
	}
	return found, nil
}

// page keeps an address only when it is one of Microsoft's, since a person will open it.
func (c *Client) page(address string) string {
	if at, err := c.Link(address); err == nil {
		return at.String()
	}
	return ""
}

// Open starts the download of one file. The caller reads it and closes it.
func (c *Client) Open(ctx context.Context, access, drive, id string) (io.ReadCloser, int64, error) {
	if drive == "" || id == "" {
		return nil, 0, ErrNoAccess
	}
	reply, err := c.get(ctx, access, c.Files+"/drives/"+url.PathEscape(drive)+"/items/"+url.PathEscape(id)+"/content")
	if err != nil {
		return nil, 0, err
	}
	if reply.StatusCode != http.StatusFound && reply.StatusCode != http.StatusTemporaryRedirect {
		_ = reply.Body.Close()
		if err := refused(reply.StatusCode); err != nil {
			return nil, 0, err
		}
		return nil, 0, ErrBusy
	}
	to := reply.Header.Get("Location")
	_ = reply.Body.Close()
	// The address opens the file by itself, so our key is not sent there.
	u, err := url.Parse(to)
	if err != nil || !c.microsofts(u, ".sharepoint.com", ".1drv.com", ".svc.ms") {
		return nil, 0, ErrBusy
	}
	if reply, err = c.get(ctx, "", to); err != nil {
		return nil, 0, err
	}
	if reply.StatusCode != http.StatusOK {
		_ = reply.Body.Close()
		if err := refused(reply.StatusCode); err != nil {
			return nil, 0, err
		}
		return nil, 0, ErrBusy
	}
	return reply.Body, reply.ContentLength, nil
}

func refused(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return ErrSignedOut
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone, http.StatusBadRequest:
		return ErrNoAccess
	case http.StatusOK:
		return nil
	}
	return ErrBusy
}

// Link reads a link a person pasted. Only SharePoint and OneDrive for work are taken;
// both live under sharepoint.com.
func (c *Client) Link(link string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || len(link) > 2000 || u.User != nil || !c.microsofts(u, ".sharepoint.com") {
		return nil, ErrNotALink
	}
	u.Fragment = ""
	return u, nil
}

func (c *Client) microsofts(u *url.URL, ends ...string) bool {
	if c.stands(u) {
		return true
	}
	if u.Scheme != "https" || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, end := range ends {
		if strings.HasSuffix(host, end) && len(host) > len(end) {
			return true
		}
	}
	return false
}

// stands is true for the stand-in itself and nothing else.
func (c *Client) stands(u *url.URL) bool {
	at, err := url.Parse(c.Files)
	return c.Local && err == nil && u.Scheme == "http" && u.Host == at.Host
}

func (c *Client) plainOrSecure(u *url.URL) bool { return u.Scheme == "https" || c.stands(u) }

func (c *Client) ask(ctx context.Context, access, address string, into any) error {
	reply, err := c.get(ctx, access, address)
	if err != nil {
		return err
	}
	defer reply.Body.Close()
	if err := refused(reply.StatusCode); err != nil {
		return err
	}
	return read(reply.Body, into)
}

func read(from io.Reader, into any) error {
	raw, err := io.ReadAll(io.LimitReader(from, mostReply+1))
	if err != nil || len(raw) > mostReply || json.Unmarshal(raw, into) != nil {
		return ErrBusy
	}
	return nil
}

func (c *Client) get(ctx context.Context, access, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, ErrBusy
	}
	request.Header.Set("User-Agent", "legalAI")
	if access != "" {
		request.Header.Set("Authorization", "Bearer "+access)
	}
	return c.do(request)
}

// longestWait is how long one call waits when Microsoft asks for patience. A job that
// needs longer is tried again later by whoever runs it.
const longestWait = 10 * time.Second

func (c *Client) do(request *http.Request) (*http.Response, error) {
	for try := 0; ; try++ {
		reply, err := c.HTTP.Do(request)
		if err != nil {
			return nil, ErrBusy // the error itself would name the address
		}
		if reply.StatusCode != http.StatusTooManyRequests && reply.StatusCode != http.StatusServiceUnavailable {
			return reply, nil
		}
		_ = reply.Body.Close()
		seconds, err := strconv.Atoi(reply.Header.Get("Retry-After"))
		pause := time.Duration(seconds) * time.Second
		if err != nil || seconds < 0 {
			pause = time.Second << try
		}
		if try >= 2 || pause > longestWait || request.Body != nil {
			return nil, ErrBusy
		}
		select {
		case <-request.Context().Done():
			return nil, ErrBusy
		case <-time.After(pause):
		}
	}
}

func (c *Client) form(ctx context.Context, path string, values url.Values, into any) (int, http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.SignIn+"/"+path, strings.NewReader(values.Encode()))
	if err != nil {
		return 0, nil, ErrBusy
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply, err := c.do(request)
	if err != nil {
		return 0, nil, err
	}
	defer reply.Body.Close()
	return reply.StatusCode, reply.Header, read(reply.Body, into)
}

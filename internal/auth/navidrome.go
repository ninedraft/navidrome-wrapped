package auth

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var errInvalidCredentials = errors.New("invalid Navidrome credentials")
var errNavidromeUnavailable = errors.New("upstream sign-in is unavailable")

type navidrome struct {
	endpoint string
	client   http.Client
	inFlight chan struct{}
}

func newNavidrome(rawURL string) (*navidrome, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(rawURL, "#") {
		return nil, errors.New("WRAPPED_NAVIDROME_URL must be an HTTPS base URL without credentials, query, or fragment")
	}
	return &navidrome{
		endpoint: u.JoinPath("rest/getUser").String(),
		inFlight: make(chan struct{}, 8),
		client: http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (n *navidrome) authenticate(ctx context.Context, username, password string) (string, error) {
	if strings.TrimSpace(username) == "" || password == "" {
		return "", errInvalidCredentials
	}
	select {
	case n.inFlight <- struct{}{}:
		defer func() { <-n.inFlight }()
	default:
		return "", errNavidromeUnavailable
	}
	salt := rand.Text()
	// Subsonic token authentication requires MD5 of the password followed by the salt.
	token := md5.Sum([]byte(password + salt))
	form := url.Values{
		"u": {username}, "username": {username},
		"t": {hex.EncodeToString(token[:])}, "s": {salt},
		"v": {"1.16.1"}, "c": {"navidrome-wrapped"}, "f": {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errNavidromeUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := n.client.Do(req)
	if err != nil {
		return "", errNavidromeUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", errNavidromeUnavailable
	}
	var body struct {
		Response struct {
			Status string `json:"status"`
			User   struct {
				Username string `json:"username"`
			} `json:"user"`
			Error *struct {
				Code int `json:"code"`
			} `json:"error"`
		} `json:"subsonic-response"`
	}
	if err := json.UnmarshalRead(http.MaxBytesReader(nil, resp.Body, 64<<10), &body); err != nil {
		return "", errNavidromeUnavailable
	}
	result := body.Response
	if result.Status == "failed" && result.Error != nil && result.Error.Code == 40 {
		return "", errInvalidCredentials
	}
	if result.Status != "ok" || result.Error != nil || strings.TrimSpace(result.User.Username) == "" {
		return "", errNavidromeUnavailable
	}
	return result.User.Username, nil
}

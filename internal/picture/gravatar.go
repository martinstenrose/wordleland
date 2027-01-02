package picture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNoGravatar means Gravatar has no picture for the address.
var ErrNoGravatar = errors.New("no gravatar for that address")

// gravatarTimeout bounds the whole request. Somebody is waiting on it.
const gravatarTimeout = 10 * time.Second

// Gravatar fetches pictures from gravatar.com.
//
// The server asks, never the reader's browser. An <img> pointing there would
// tell Gravatar who reads the board and when, and hand every reader a hash of
// each player's address.
type Gravatar struct {
	baseURL string
	client  *http.Client
}

// NewGravatar builds a client. An empty baseURL means the real service.
func NewGravatar(baseURL string) *Gravatar {
	if baseURL == "" {
		baseURL = "https://gravatar.com"
	}
	return &Gravatar{baseURL: baseURL, client: &http.Client{Timeout: gravatarTimeout}}
}

// Fetch asks for the picture belonging to an address, and returns
// ErrNoGravatar when there is none.
func (g *Gravatar) Fetch(ctx context.Context, email string) (Cut, error) {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	// d=404: say there is none, rather than draw a placeholder that would
	// then be stored as somebody's picture. r=g: the mildest rating.
	query := url.Values{"s": {strconv.Itoa(Size)}, "d": {"404"}, "r": {"g"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		g.baseURL+"/avatar/"+hex.EncodeToString(sum[:])+"?"+query.Encode(), nil)
	if err != nil {
		return Cut{}, fmt.Errorf("build gravatar request: %w", err)
	}
	// Only what Cuts can read; no WebP.
	req.Header.Set("Accept", "image/jpeg, image/png, image/gif")

	res, err := g.client.Do(req)
	if err != nil {
		// Without the URL, which names the address by its hash and would
		// end up in the log.
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		return Cut{}, fmt.Errorf("ask gravatar: %w", err)
	}
	defer res.Body.Close()

	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Cut{}, ErrNoGravatar
	default:
		return Cut{}, fmt.Errorf("ask gravatar: status %d", res.StatusCode)
	}
	// One byte over, so Cuts can tell too much from just enough.
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if err != nil {
		return Cut{}, fmt.Errorf("read gravatar: %w", err)
	}
	cuts, err := Cuts(data)
	if err != nil {
		return Cut{}, err
	}
	// What was asked for is square, and so one cut; were it not, the middle
	// is the one in the middle.
	return cuts[len(cuts)/2], nil
}

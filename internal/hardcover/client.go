package hardcover

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const apiURL = "https://api.hardcover.app/v1/graphql"

type vars = map[string]any

type client struct {
	url, token string
	interval   time.Duration
	next       time.Time
}

// Metadata batches, detail requests and any opt-in exports share the
// account quota. Waiters can leave without reserving a future request.
var throttle struct {
	sync.Mutex
	next time.Time
}

func waitForSlot(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		throttle.Lock()
		delay := time.Until(throttle.next)
		if delay <= 0 {
			throttle.next = time.Now().Add(1100 * time.Millisecond)
		}
		throttle.Unlock()
		if delay <= 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

var transport = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *client) query(ctx context.Context, query string, variables vars, out any) error {
	body, err := json.Marshal(vars{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("User-Agent", "Quilt")
	request.Header.Set("Content-Type", "application/json")
	if c.url == apiURL {
		if err := waitForSlot(ctx); err != nil {
			return err
		}
	} else if delay := time.Until(c.next); delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	c.next = time.Now().Add(c.interval)
	resp, err := transport.Do(request)
	if err != nil {
		return fmt.Errorf("Hardcover request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Hardcover returned HTTP %d", resp.StatusCode)
	}
	// Avoid logging GraphQL error bodies, which may echo private variables.
	var reply struct {
		Data   json.RawMessage
		Errors []json.RawMessage
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&reply) != nil || len(reply.Errors) > 0 || json.Unmarshal(reply.Data, out) != nil {
		return errors.New("Hardcover query failed")
	}
	return nil
}

// Every mutation aliases its result to 'saved'. Hardcover can refuse writes
// with a successful HTTP status and no top-level GraphQL errors.
func (c *client) write(ctx context.Context, query string, variables vars) error {
	var response struct {
		Saved struct {
			ID     int
			Error  string
			Errors json.RawMessage
		}
	}
	if err := c.query(ctx, query, variables, &response); err != nil {
		return err
	}
	if response.Saved.ID <= 0 || response.Saved.Error != "" {
		return errors.New("Hardcover refused change")
	}
	switch string(response.Saved.Errors) {
	case "", "null", "[]", "{}":
		return nil
	default:
		return errors.New("Hardcover refused journal change")
	}
}

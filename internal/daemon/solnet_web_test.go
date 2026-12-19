package daemon

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestSiblingWebsiteTransportBoundsSetup(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := false
	tr := siblingWebsiteTransport(func(ctx context.Context) (net.Conn, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Second {
			t.Fatal("missing bounded dial deadline")
		}
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}, func(elapsed time.Duration, ok bool) {
		observed = !ok && elapsed >= 0
	})
	if !tr.DisableKeepAlives || tr.ResponseHeaderTimeout != 15*time.Second {
		t.Fatal("transport must not reuse connections and must bound response headers")
	}
	_, err := tr.DialContext(parent, "tcp", "unused")
	if !errors.Is(err, context.Canceled) || !observed {
		t.Fatalf("dial result = %v, observed = %v", err, observed)
	}
}

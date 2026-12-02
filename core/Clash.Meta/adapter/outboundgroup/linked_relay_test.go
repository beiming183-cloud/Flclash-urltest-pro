package outboundgroup

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter/provider"
	C "github.com/metacubex/mihomo/constant"
	P "github.com/metacubex/mihomo/constant/provider"
)

type testRelay struct {
	C.Proxy
	id     string
	latest C.DelayHistory
}

func (p *testRelay) Name() string { return p.id }
func (p *testRelay) LatestRelaySample(url string) C.DelayHistory {
	if url == "probe" {
		return p.latest
	}
	return C.DelayHistory{}
}

func TestLinkedRelaySelection(t *testing.T) {
	now := time.Now()
	r := &relaySelection{url: "probe"}
	a := &testRelay{id: "A"}
	b := &testRelay{id: "B"}
	ps := []C.Proxy{a, b}
	parents := map[string]relayRole{"B": relayPrimary}
	check := func(want C.Proxy) {
		t.Helper()
		if got := r.pick(ps, parents, now); got != want {
			t.Fatalf("got %s want %s", got.Name(), want.Name())
		}
	}
	check(b)
	a.latest = C.DelayHistory{Time: now, Delay: 100}
	b.latest = C.DelayHistory{Time: now, Delay: 200}
	check(b)
	a.latest.Delay = 200
	check(b)
	b.latest.Delay = 0
	check(b)
	a.latest.Time = now.Add(-3 * time.Minute)
	check(b)
	b.latest.Time = time.Time{}
	check(b)
}

func TestLinkedRelayRotation(t *testing.T) {
	r := &relaySelection{url: "probe"}
	ps := make([]C.Proxy, 165)
	for i := range ps {
		ps[i] = &testRelay{id: fmt.Sprint(i)}
	}
	seen := map[string]bool{}
	for i := 0; i < 25; i++ {
		batch := r.batch(ps)
		if len(batch) != 8 {
			t.Fatal(len(batch))
		}
		for _, p := range batch {
			seen[p.Name()] = true
		}
	}
	if len(seen) != len(ps) {
		t.Fatalf("covered %d/%d", len(seen), len(ps))
	}
	p := ps[110].(*testRelay)
	p.latest = C.DelayHistory{Time: time.Now(), Delay: 29}
	if batch := r.batch(ps); len(batch) != 5 || batch[0] != p {
		t.Fatal("healthy winner is not in bounded sample")
	}
}

type dialTestRelay struct {
	*testRelay
	calls  int
	target string
	dial   func(context.Context) error
}
type connectedRelay struct{ C.Conn }

func (*connectedRelay) AppendToChains(C.ProxyAdapter) {}
func (*connectedRelay) Upstream() any                 { return nil }

func (p *dialTestRelay) DialContext(ctx context.Context, m *C.Metadata) (C.Conn, error) {
	p.calls++
	p.target = m.RemoteAddress()
	if err := p.dial(ctx); err != nil {
		return nil, err
	}
	return &connectedRelay{}, nil
}

func TestRelayRetryAndPin(t *testing.T) {
	now := time.Now()
	r := &relaySelection{url: "probe"}
	a := &dialTestRelay{testRelay: &testRelay{id: "A"}, dial: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	b := &dialTestRelay{testRelay: &testRelay{id: "B"}, dial: func(context.Context) error { return nil }}
	ps := []C.Proxy{a, b}
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	conn, winner, err := r.dial(ctx, &C.Metadata{}, a, ps, false)
	if err != nil || conn == nil || winner != b || a.calls != 1 || b.calls != 1 {
		t.Fatalf("retry: %v, %v", winner, err)
	}
	if got := r.pick(ps, map[string]relayRole{"A": relayPrimary}, time.Now()); got != b {
		t.Fatal("failed parent immediately reselected")
	}
	a.dial = func(context.Context) error { return errors.New("relay unavailable") }
	if _, _, err = r.dial(context.Background(), &C.Metadata{}, a, ps, true); err == nil || b.calls != 1 {
		t.Fatal("pin bypassed")
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if _, _, err = r.dial(canceled, &C.Metadata{}, a, ps, false); !errors.Is(err, context.Canceled) || a.calls != 2 {
		t.Fatal("canceled request retried")
	}
	r.record("A", now, true)
	if got := r.pick(ps, map[string]relayRole{"A": relayPrimary}, time.Now()); got != b {
		t.Fatal("out of order success erased failure")
	}
}

func TestRelayDialResultsWithSameStartTime(t *testing.T) {
	now := time.Now()
	r := &relaySelection{url: "probe"}
	a, b := &testRelay{id: "A"}, &testRelay{id: "B"}
	ps := []C.Proxy{a, b}
	parents := map[string]relayRole{"A": relayPrimary}
	r.record("A", now, false)
	r.record("A", now, true)
	if r.pick(ps, parents, now) != b {
		t.Fatal("success with indistinguishable start time cleared cooldown")
	}
	later := now.Add(time.Nanosecond)
	r.record("A", later, true)
	if r.pick(ps, parents, later) != a {
		t.Fatal("newer success did not restore parent")
	}
}

func TestTwoResidentialParentsBeatUnrelatedProbe(t *testing.T) {
	now := time.Now()
	r := &relaySelection{url: "probe"}
	a := &testRelay{id: "A", latest: C.DelayHistory{Time: now, Delay: 300}}
	b := &testRelay{id: "B", latest: C.DelayHistory{Time: now, Delay: 180}}
	c := &testRelay{id: "C", latest: C.DelayHistory{Time: now, Delay: 40}}
	ps := []C.Proxy{c, a, b}
	parents := map[string]relayRole{"A": relayPrimary, "B": relayPrimary}
	if r.pick(ps, parents, now) != b {
		t.Fatal("did not follow faster parent")
	}
	a.latest, b.latest = C.DelayHistory{}, C.DelayHistory{}
	r.record("B", now, true)
	if r.pick(ps, parents, now) != b {
		t.Fatal("missing direct delay displaced working parent")
	}
	if r.next(ps, parents, now, map[string]bool{"B": true}) != a {
		t.Fatal("did not try second parent")
	}
	if r.next(ps, parents, now, map[string]bool{"B": true, "A": true}) != c {
		t.Fatal("ordinary pool fallback missing")
	}
}

func TestAirportDialsVerifiedResidentialRelaysDirectly(t *testing.T) {
	source, residentialA, residentialB, _ := testStable(t)
	r := &relaySelection{sources: []*Stable{source}, url: "probe"}
	roles := r.parents()
	unrelated := &dialTestRelay{
		testRelay: &testRelay{id: "unrelated", latest: C.DelayHistory{Time: time.Now(), Delay: 1}},
		dial:      func(context.Context) error { return errors.New("unexpected unrelated relay") },
	}
	candidates := []C.Proxy{unrelated}
	var main, spare *dialTestRelay
	for name, role := range roles {
		p := &dialTestRelay{testRelay: &testRelay{id: name, latest: C.DelayHistory{Time: time.Now()}}}
		if role == relayPrimary {
			main = p
			p.dial = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		} else {
			spare = p
			p.dial = func(context.Context) error { return nil }
		}
		candidates = append(candidates, p)
	}
	if main == nil || spare == nil {
		t.Fatal("missing verified parent or spare", roles)
	}
	hc := provider.NewHealthCheck(candidates, "", 0, 0, true, nil)
	pd, err := provider.NewCompatibleProvider("relays", candidates, hc)
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewURLTest(GroupCommonOption{Name: "airport", URL: "probe"}, URLTestOption{}, candidates[0], []P.ProxyProvider{pd})
	if err != nil {
		t.Fatal(err)
	}
	g.linkRelays(r)
	meta := &C.Metadata{NetWork: C.TCP}
	meta.SetRemoteAddress("x.com:443")
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	conn, err := g.DialContext(ctx, meta)
	if err != nil || conn == nil || main.calls != 1 || spare.calls != 1 || g.Now() != spare.Name() {
		t.Fatalf("fallback: %v, %d/%d, %s", err, main.calls, spare.calls, g.Now())
	}
	if spare.target != "x.com:443" || unrelated.calls != 0 || residentialA.payload.Load() != 0 || residentialB.payload.Load() != 0 {
		t.Fatal("used residential path")
	}
	if _, err = g.DialContext(context.Background(), meta); err != nil || main.calls != 1 || spare.calls != 2 {
		t.Fatal("working ordinary relay not retained", err)
	}
	source.engine.Invalidate()
	if len(r.parents()) != 0 {
		t.Fatal("invalidated routes used as verified hints")
	}
}

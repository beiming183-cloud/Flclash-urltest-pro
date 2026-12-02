package outboundgroup

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

type relaySelection struct {
	sources []*Stable
	url     string
	cursor  int
	stateMu sync.Mutex
	lastOK  string
	epoch   int64
	results map[string]relayDialResult
	mu      sync.Mutex
}

func parseRelaySelection(opt *GroupCommonOption, mapping map[string]C.Proxy) (*relaySelection, error) {
	if len(opt.Use) > 0 || opt.IncludeAll || opt.IncludeAllProviders || opt.IncludeAllProxies || opt.Filter != "" || opt.ExcludeFilter != "" || opt.ExcludeType != "" {
		return nil, errors.New("relay-url-test requires explicit groups and relay nodes")
	}
	if opt.URL == "" {
		opt.URL = C.DefaultTestURL
	}
	r := &relaySelection{url: opt.URL}
	var leaves []string
	seen := map[string]bool{}
	for _, name := range opt.Proxies {
		if seen[name] {
			continue
		}
		seen[name] = true
		p := mapping[name]
		if p == nil {
			return nil, fmt.Errorf("unknown relay source or node %q", name)
		}
		if g, ok := p.Adapter().(*Stable); ok {
			r.sources = append(r.sources, g)
			continue
		}
		if _, ok := p.Adapter().(ProxyGroup); ok || p.ProxyInfo().DialerProxy != "" || p.Type() == C.Direct || p.Type() == C.Reject || p.Type() == C.Pass || p.Type() == C.Compatible {
			return nil, fmt.Errorf("invalid airport relay %q", name)
		}
		leaves = append(leaves, name)
	}
	if len(r.sources) == 0 || len(leaves) == 0 {
		return nil, errors.New("relay-url-test requires residential sources and airport relays")
	}
	opt.Proxies = leaves
	opt.Type = "url-test"
	return r, nil
}

type relayRole uint8

const (
	relayUnlinked relayRole = iota
	relayStandby
	relayPrimary
)

func (r *relaySelection) parents() map[string]relayRole {
	names := make(map[string]relayRole, len(r.sources))
	for _, s := range r.sources {
		primary, ids := s.engine.FreshActive()
		for _, id := range ids {
			if p := s.byID[id]; p != nil {
				relay := p.ProxyInfo().DialerProxy
				if id == primary {
					names[relay] = relayPrimary
				} else if names[relay] == relayUnlinked {
					names[relay] = relayStandby
				}
			}
		}
	}
	return names
}

func (r *relaySelection) sample(p C.Proxy, now time.Time) C.DelayHistory {
	s, ok := p.(interface{ LatestRelaySample(string) C.DelayHistory })
	if !ok {
		return C.DelayHistory{}
	}
	h := s.LatestRelaySample(r.url)
	if h.Time.UnixNano() < ordinaryRecoveryStart.Load() || h.Time.After(now) || now.Sub(h.Time) > 2*time.Minute {
		return C.DelayHistory{}
	}
	return h
}

type relayDialResult struct {
	started     time.Time
	failedUntil time.Time
}

func (r *relaySelection) resetEpoch() {
	epoch := ordinaryRecoveryStart.Load()
	if r.epoch != epoch {
		r.epoch, r.lastOK, r.results = epoch, "", nil
	}
}

func (r *relaySelection) record(name string, started time.Time, ok bool) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	r.resetEpoch()
	previous := r.results[name]
	if started.UnixNano() < r.epoch || started.Before(previous.started) {
		return
	}
	if ok && started.Equal(previous.started) && !previous.failedUntil.IsZero() {
		return
	}
	if r.results == nil {
		r.results = make(map[string]relayDialResult)
	}
	result := relayDialResult{started: started}
	if ok {
		r.lastOK = name
	} else {
		result.failedUntil = time.Now().Add(20 * time.Second)
	}
	r.results[name] = result
}

func (r *relaySelection) pick(ps []C.Proxy, parents map[string]relayRole, now time.Time) C.Proxy {
	return r.next(ps, parents, now, nil)
}

func (r *relaySelection) next(ps []C.Proxy, parents map[string]relayRole, now time.Time, tried map[string]bool) C.Proxy {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	r.resetEpoch()
	var best C.Proxy
	bestTier := 7
	var bestDelay uint16
	for _, p := range ps {
		name := p.Name()
		if tried[name] {
			continue
		}
		h := r.sample(p, now)
		tier := 6
		result := r.results[name]
		switch {
		case now.Before(result.failedUntil):
			tier = 8
		case name == r.lastOK && result.failedUntil.IsZero() && now.Sub(result.started) < 20*time.Second:
			tier = 0
		case parents[name] == relayPrimary && h.Delay > 0:
			tier = 1
		case parents[name] == relayPrimary:
			tier = 2
		case parents[name] == relayStandby && h.Delay > 0:
			tier = 3
		case parents[name] == relayStandby:
			tier = 4
		case h.Delay > 0:
			tier = 5
		case !h.Time.IsZero():
			tier = 7
		}
		if best == nil || tier < bestTier || (tier == bestTier && (h.Delay < bestDelay || h.Delay == bestDelay && name == r.lastOK)) {
			best, bestTier, bestDelay = p, tier, h.Delay
		}
	}
	return best
}

func (r *relaySelection) dial(ctx context.Context, metadata *C.Metadata, first C.Proxy, proxies []C.Proxy, fixed bool) (C.Conn, C.Proxy, error) {
	limit := len(proxies)
	if limit > 3 {
		limit = 3
	}
	if fixed {
		limit = 1
	}
	tried := make(map[string]bool, limit)
	proxy := first
	var err error
	for attempt := 0; attempt < limit; attempt++ {
		if ctx.Err() != nil {
			return nil, proxy, ctx.Err()
		}
		if attempt > 0 {
			proxy = r.next(proxies, r.parents(), time.Now(), tried)
		}
		tried[proxy.Name()] = true
		attemptCtx := ctx
		cancel := func() {}
		if attempt+1 < limit {
			budget := 2500 * time.Millisecond
			if deadline, ok := ctx.Deadline(); ok {
				if share := time.Until(deadline) / 2; share < budget {
					budget = share
				}
			}
			attemptCtx, cancel = context.WithTimeout(ctx, budget)
		}
		started := time.Now()
		var conn C.Conn
		conn, err = proxy.DialContext(attemptCtx, metadata.Clone())
		cancel()
		if ctx.Err() != nil {
			if conn != nil {
				conn.Close()
			}
			return nil, proxy, ctx.Err()
		}
		if !fixed {
			r.record(proxy.Name(), started, err == nil)
		}
		if err == nil {
			return conn, proxy, nil
		}
		if conn != nil {
			conn.Close()
		}
	}
	return nil, proxy, err
}

func (r *relaySelection) batch(ps []C.Proxy) []C.Proxy {
	if len(ps) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	parents := r.parents()
	out := make([]C.Proxy, 0, 8)
	seen := map[string]bool{}
	add := func(p C.Proxy) {
		if !seen[p.Name()] {
			out = append(out, p)
			seen[p.Name()] = true
		}
	}
	best := r.pick(ps, parents, now)
	add(best)
	for _, p := range ps {
		if parents[p.Name()] == relayPrimary {
			add(p)
		}
	}
	budget := 5
	if r.sample(best, now).Delay == 0 {
		budget = 8
	}
	for i := 0; i < len(ps) && len(out) < budget; i++ {
		p := ps[r.cursor%len(ps)]
		r.cursor = (r.cursor + 1) % len(ps)
		add(p)
	}
	return out
}

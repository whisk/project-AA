package ai

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// BuildOptions carries configuration passed when instantiating a registered AI Player.
type BuildOptions struct {
	Team       int
	Seed       int64
	Mastery    string // optional override (e.g. "novice", "standard", "veteran")
	Aggression string // optional override (e.g. "coward", "calm", "aggressive")
	AIvsAI     bool   // true when both players are AI-controlled
}

// Factory constructs an ai.Player from BuildOptions.
type Factory func(opts BuildOptions) (Player, error)

var (
	regMu     sync.RWMutex
	factories = make(map[string]Factory)
)

// Register registers an AI implementation under name (e.g. "basic", "strong").
// New AI packages self-register from init() so they can be selected via -ai <name>
// or cmd/tourney without editing engine or client code.
func Register(name string, fn Factory) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" || fn == nil {
		panic("ai.Register: empty name or nil Factory")
	}
	regMu.Lock()
	factories[key] = fn
	regMu.Unlock()
}

// RegisteredNames returns all registered AI implementation names sorted alphabetically.
func RegisteredNames() []string {
	regMu.RLock()
	out := make([]string, 0, len(factories))
	for k := range factories {
		out = append(out, k)
	}
	regMu.RUnlock()
	sort.Strings(out)
	return out
}

// Create instantiates a registered AI Player from spec.
// spec accepts either "<name>" (e.g. "basic") or "<name>:<mastery>/<aggression>"
// (e.g. "basic:veteran/aggressive"), with explicit opts.Mastery / opts.Aggression taking precedence.
func Create(spec string, opts BuildOptions) (Player, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		raw = "basic"
	}
	name := raw
	if colon := strings.IndexByte(raw, ':'); colon >= 0 {
		name = raw[:colon]
		rest := raw[colon+1:]
		parts := strings.SplitN(rest, "/", 2)
		if opts.Mastery == "" && len(parts) >= 1 && parts[0] != "" {
			opts.Mastery = parts[0]
		}
		if opts.Aggression == "" && len(parts) == 2 && parts[1] != "" {
			opts.Aggression = parts[1]
		}
	}
	key := strings.ToLower(strings.TrimSpace(name))
	regMu.RLock()
	fn, ok := factories[key]
	regMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown AI %q (registered: %s)", key, strings.Join(RegisteredNames(), ", "))
	}
	return fn(opts)
}

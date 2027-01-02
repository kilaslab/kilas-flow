//go:build linux

package python

import "github.com/goccy/go-python/internal"

// Snapshot is a booted interpreter, prepared once, that instances start from
// (KilasFlow's addition; see internal/snapshot.go).
type Snapshot struct{ raw *internal.Snapshot }

// NewSnapshot boots cfg, runs prepare in it and keeps the result.
func NewSnapshot(cfg Config, prepare func(*Python) error) (*Snapshot, error) {
	raw, err := internal.NewSnapshot(func() (*internal.Python, error) {
		p, err := New(cfg)
		if err != nil {
			return nil, err
		}
		if err := prepare(p); err != nil {
			return nil, err
		}
		return p.raw, nil
	}, cfg.MaxMemoryBytes)
	return &Snapshot{raw: raw}, err
}

// New starts an instance from the snapshot; discard frees it.
func (s *Snapshot) New(cfg Config) (p *Python, discard func(), err error) {
	p = &Python{}
	raw, discard, err := s.raw.New(internal.InstanceOptions{
		Env: cfg.Env, FS: cfg.FS, Dial: cfg.Dial, Resolve: cfg.Resolve, Exec: cfg.Exec,
		Stdin: cfg.Stdin, Stdout: cfg.Stdout, Stderr: cfg.Stderr,
	})
	if err != nil {
		return nil, nil, err
	}
	raw.UserHandler = p.handleUserCallback
	p.raw = raw
	return p, discard, nil
}

package fener

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Manager tek seferde bir tarama yürütür ve son sonucu bellekte tutar.
type Manager struct {
	mu       sync.Mutex
	running  bool
	root     string
	started  time.Time
	progress *Progress
	cancel   context.CancelFunc
	last     *Result
	lastErr  string
}

// Status tarama durumu (API).
type Status struct {
	State    string    `json:"state"` // idle | running | done | error
	Root     string    `json:"root,omitempty"`
	Started  int64     `json:"started,omitempty"`
	Finished int64     `json:"finished,omitempty"`
	Progress *Progress `json:"progress,omitempty"`
	Error    string    `json:"error,omitempty"`
	Size     int64     `json:"size,omitempty"`
	Files    int64     `json:"files,omitempty"`
	Errors   int64     `json:"errors,omitempty"`
	Skipped  []string  `json:"skipped,omitempty"`
}

var ErrBusy = errors.New("bir tarama zaten sürüyor")

// Start arka planda taramayı başlatır.
func (m *Manager) Start(root string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.running, m.root, m.started, m.progress, m.cancel, m.lastErr = true, root, time.Now(), &Progress{}, cancel, ""
	prog := m.progress
	go func() {
		res, err := Scan(ctx, root, prog)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.running, m.cancel = false, nil
		cancel()
		switch {
		case errors.Is(err, context.Canceled):
			m.lastErr = "" // iptal: önceki sonuç kalır
		case err != nil:
			m.lastErr = err.Error()
		default:
			m.last = res
		}
	}()
	return nil
}

// Cancel süren taramayı durdurur.
func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
}

// Result son tamamlanan tarama (yoksa nil).
func (m *Manager) Result() *Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last
}

// Status durumu döner.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		p := m.progress.Snapshot()
		return Status{State: "running", Root: m.root, Started: m.started.Unix(), Progress: &p}
	}
	if m.lastErr != "" {
		return Status{State: "error", Root: m.root, Error: m.lastErr}
	}
	if m.last == nil {
		return Status{State: "idle"}
	}
	r := m.last
	return Status{State: "done", Root: r.RootPath, Started: r.Started.Unix(), Finished: r.Finished.Unix(),
		Size: r.Root.Size, Files: r.Root.Files, Errors: r.Errors, Skipped: r.Skipped}
}

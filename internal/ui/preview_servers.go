package mcodeui

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	browserServerOutputMaxBytes = 16 << 10
	browserServerMaxCandidates  = 24
	browserServerProbeTimeout   = 800 * time.Millisecond
	browserServerExpiry         = 2 * time.Minute
)

// 测试会缩短探测周期以避免真实长等待，保持包级变量并在启动后台协程前读取快照。
var browserServerProbeInterval = 2 * time.Second

type browserServerCandidate struct {
	threadID, workspace, url, source string
	lastSeen                         time.Time
	alive, evidence                  bool
}
type browserServerDiscovery struct {
	mu                  sync.Mutex
	threadID, workspace string
	visible             bool
	candidates          map[string]*browserServerCandidate
	cancel              context.CancelFunc
	lastProbe           time.Time
	newCount            int
	generation          uint64
}

var browserServerDiscoveries = struct {
	sync.Mutex
	states map[*chatState]*browserServerDiscovery
}{states: make(map[*chatState]*browserServerDiscovery)}
var browserServerURLPattern = regexp.MustCompile(`https?://(?:localhost|127\.0\.0\.1|\[::1\]|0\.0\.0\.0)(?::[0-9]{1,5})?(?:[^\s<>"']*)?`)

func browserServerOrigin(raw string) string {
	u, err := url.Parse(strings.TrimRight(raw, ".,;:!?)]}\"'"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "localhost", "127.0.0.1", "::1":
	case "0.0.0.0":
		host = "localhost"
	default:
		return ""
	}
	port := u.Port()
	if port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return ""
		}
	}
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port)
}
func browserServerURLs(text string) []string {
	if len(text) > browserServerOutputMaxBytes {
		text = text[len(text)-browserServerOutputMaxBytes:]
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range browserServerURLPattern.FindAllString(text, -1) {
		origin := browserServerOrigin(raw)
		if origin != "" && !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out
}
func browserServerDiscoveryFor(s *chatState) *browserServerDiscovery {
	browserServerDiscoveries.Lock()
	defer browserServerDiscoveries.Unlock()
	d := browserServerDiscoveries.states[s]
	if d == nil {
		d = &browserServerDiscovery{candidates: make(map[string]*browserServerCandidate)}
		browserServerDiscoveries.states[s] = d
	}
	return d
}
func browserServerObserveToolOutput(s *chatState, update ThreadUpdate) {
	if s == nil || update.ThreadID == "" {
		return
	}
	s.mu.Lock()
	active := s.selectedThreadID == update.ThreadID
	slot := inspectorExistingSessionLocked(s, update.ThreadID)
	active = active && slot != nil && slot.Open && slot.Active == sidePanePreviewID
	s.mu.Unlock()
	if !active {
		return
	}
	_, root, main := getSelectedThreadDirs(s)
	workspace := root + "\x00" + main
	d := browserServerDiscoveryFor(s)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.threadID != update.ThreadID || d.workspace != workspace {
		d.stopLocked()
		d.threadID, d.workspace = update.ThreadID, workspace
		d.candidates = make(map[string]*browserServerCandidate)
	}
	d.visible = true
	for _, m := range update.Messages {
		if m.Role != "tool" || m.Text == "" {
			continue
		}
		for _, origin := range browserServerURLs(m.Text) {
			d.addLocked(update.ThreadID, workspace, origin, "tool")
		}
	}
}
func (d *browserServerDiscovery) addLocked(tid, workspace, origin, source string) {
	now := time.Now()
	c := d.candidates[origin]
	if c == nil {
		if len(d.candidates) >= browserServerMaxCandidates {
			return
		}
		c = &browserServerCandidate{threadID: tid, workspace: workspace, url: origin, source: source}
		d.candidates[origin] = c
		d.newCount++
	}
	c.evidence = true
	c.lastSeen = now
	c.source = source
}
func (d *browserServerDiscovery) stopLocked() {
	d.generation++
	d.visible = false
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}
func browserServerDiscoveryStop(s *chatState) {
	if s == nil {
		return
	}
	browserServerDiscoveries.Lock()
	d := browserServerDiscoveries.states[s]
	browserServerDiscoveries.Unlock()
	if d != nil {
		d.mu.Lock()
		d.stopLocked()
		d.mu.Unlock()
	}
}
func browserServerDiscoveryDispose(s *chatState) {
	if s == nil {
		return
	}
	browserServerDiscoveries.Lock()
	d := browserServerDiscoveries.states[s]
	delete(browserServerDiscoveries.states, s)
	browserServerDiscoveries.Unlock()
	if d != nil {
		d.mu.Lock()
		d.stopLocked()
		d.mu.Unlock()
	}
}
func browserServerProbe(ctx context.Context, url string) bool {
	client := &http.Client{Timeout: browserServerProbeTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}
func browserServerDiscoveryTick(s *chatState, threadID string) {
	c := ui.Current()
	if c == nil || s == nil || threadID == "" {
		return
	}
	d := browserServerDiscoveryFor(s)
	d.mu.Lock()
	if d.threadID != threadID || !d.visible {
		d.stopLocked()
		d.mu.Unlock()
		return
	}
	if d.cancel != nil || len(d.candidates) == 0 {
		d.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	generation := d.generation
	interval := browserServerProbeInterval
	d.mu.Unlock()
	go func() {
		defer cancel()
		defer func() {
			d.mu.Lock()
			if d.generation == generation {
				d.cancel = nil
			}
			d.mu.Unlock()
		}()
		for {
			d.mu.Lock()
			if ctx.Err() != nil || !d.visible || d.generation != generation {
				d.mu.Unlock()
				return
			}
			now := time.Now()
			var targets []*browserServerCandidate
			for key, candidate := range d.candidates {
				if !candidate.alive && now.Sub(candidate.lastSeen) > browserServerExpiry {
					delete(d.candidates, key)
				} else if candidate.evidence {
					targets = append(targets, candidate)
				}
			}
			if len(targets) == 0 {
				d.mu.Unlock()
				return
			}
			d.lastProbe = now
			d.mu.Unlock()
			for _, candidate := range targets {
				alive := browserServerProbe(ctx, candidate.url)
				d.mu.Lock()
				live := ctx.Err() == nil && d.visible && d.generation == generation && d.candidates[candidate.url] == candidate
				changed := live && candidate.alive != alive
				if live {
					candidate.alive = alive
				}
				d.mu.Unlock()
				if !live {
					return
				}
				if changed {
					s.invalidate()
				}
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

func renderBrowserServerCandidates(s *chatState, threadID string, quickPorts []string) {
	if s != nil && threadID != "" {
		s.mu.Lock()
		active := s.selectedThreadID == threadID
		if slot := inspectorExistingSessionLocked(s, threadID); slot == nil || !slot.Open || slot.Active != sidePanePreviewID {
			active = false
		}
		s.mu.Unlock()
		if active {
			_, root, main := getSelectedThreadDirs(s)
			d := browserServerDiscoveryFor(s)
			d.mu.Lock()
			if d.threadID != threadID || d.workspace != root+"\x00"+main {
				d.stopLocked()
				d.threadID, d.workspace = threadID, root+"\x00"+main
				d.candidates = make(map[string]*browserServerCandidate)
			}
			d.visible = true
			d.mu.Unlock()
		}
	}
	browserServerDiscoveryTick(s, threadID)
	d := browserServerDiscoveryFor(s)
	d.mu.Lock()
	var discovered []browserServerCandidate
	for _, x := range d.candidates {
		if x.evidence && x.alive {
			discovered = append(discovered, *x)
		}
	}
	newCount := d.newCount
	d.newCount = 0
	d.mu.Unlock()
	render := func(key, label, target string) {
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		btn := ui.ButtonBase().Key(key).Label(label).Tooltip(target).Style(ui.Style{Radius: RadiusXS, Padding: style.Pad(Space0, Space2), Background: ThemeOverlay(.06)}).Transition(motionListItem())
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		btnScale := motionPressScale(btn, "button-press-scale", btn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		btn.Scale(btnScale, btnScale)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if btn.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeHover())
		}
		btn.OnClick(func() {
			openPreviewURL(s, target)
		})
		btn.Children(func() {
			ui.Text(label).Style(ui.Style{FontSize: codeFontSize(), Font: "monospace", FontWeight: 500, TextColor: ThemeSecondaryText()})
		})
	}
	for _, x := range discovered {
		render("preview-server-"+x.url, x.url, x.url)
	}
	for _, port := range quickPorts {
		render("preview-port-"+port, port, "http://localhost:"+port)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if newCount > 0 {
		count := newCount
		badge := ui.Row().Key("preview-server-discovery-badge").Style(ui.Style{Gap: Space1, Align: style.Center})
		badge.Children(func() {
			ui.Text("+").Style(ui.Style{FontSize: uiFont(TypeCaption)})
			// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
			prev := ui.Local(badge, "server-count", func() int { return count })
			_, fade := motionNumberProgress(badge, *prev != count)
			*prev = count
			ui.Text(strconv.Itoa(count)).Style(ui.Style{FontSize: codeFontSize(), TextColor: ThemeAccent().Alpha(fade)})
		})
	}
}

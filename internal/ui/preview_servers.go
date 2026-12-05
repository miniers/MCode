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
	if d.threadID != update.ThreadID || d.workspace != workspace {
		d.stopLocked()
		d.threadID, d.workspace = update.ThreadID, workspace
		d.candidates = make(map[string]*browserServerCandidate)
	}
	d.visible = true
	previousCount := d.newCount
	for _, m := range update.Messages {
		if m.Role != "tool" || m.Text == "" {
			continue
		}
		for _, origin := range browserServerURLs(m.Text) {
			d.addLocked(update.ThreadID, workspace, origin, "tool")
		}
	}
	added := d.newCount != previousCount
	d.mu.Unlock()
	if added {
		s.previewInvalidate()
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
					s.previewInvalidate()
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
	prevCount := 0
	numAnim := newMotionNumber()
	ui.Dynamic(func() {
		if s != nil {
			s.previewSignal().Get()
		}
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
			btn := ui.ButtonBase().Key(key).Label(label).Tooltip(target).
				Style(style.Dynamic(func() style.Attr {
					pressed := motionPressScale(true)
					st := style.Of(
						style.Radius(RadiusXS),
						style.Padding(Space0, Space2),
						style.Background(ThemeOverlay(.06)),
						style.Hover(style.Background(ThemeHover())),
						style.Pressed(pressed),
					)
					if !reduceMotion() {
						st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
					}
					return style.Of(st, motionListItem())
				})).
				OnClick(func() {
					openPreviewURL(s, target)
				})
			btn.Children(func() {
				ui.Text(label).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(codeFontSize()), style.Font("monospace"), style.FontWeight(500), style.TextColor(ThemeSecondaryText()))
				}))
			})
		}
		for _, x := range discovered {
			render("preview-server-"+x.url, x.url, x.url)
		}
		for _, port := range quickPorts {
			render("preview-port-"+port, port, "http://localhost:"+port)
		}
		if newCount > 0 {
			count := newCount
			if prevCount != count {
				prevCount = count
				numAnim.Play()
			}
			ui.Row().Key("preview-server-discovery-badge").Style(style.Gap(Space1), style.Align(style.Center)).Children(func() {
				ui.Text("+").Style(style.FontSize(uiFont(TypeCaption)))
				ui.Text(strconv.Itoa(count)).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(codeFontSize()), style.TextColor(ThemeAccent().Alpha(numAnim.fade.Get())))
				}))
			})
		}
	})
}

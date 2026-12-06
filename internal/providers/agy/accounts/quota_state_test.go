package accounts

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"mcode/internal/providers/agy/quota"
)

func TestQuotaRefreshStatesBatch(t *testing.T) {
	var m *Manager
	var first, second string
	states := make(map[string][]string)
	now := time.Now()
	var err error
	m, err = NewManager(Options{
		DataDir: t.TempDir(), HostHome: t.TempDir(),
		Now: func() time.Time { return now },
		QuotaProbe: func(context.Context, string, []string, []string, bool) (quota.Result, error) {
			return mockQuotaResult(), nil
		},
		OnQuotaChange: func(id string) {
			acc, _ := m.Get(id)
			states[id] = append(states[id], acc.QuotaRefresh)
			if id != first || acc.QuotaRefresh != QuotaRefreshIdle {
				return
			}
			if acc.QuotaReadAt != now.UTC().Format(time.RFC3339) || acc.Quota[quota.GroupGemini].UsedPercent != 20 {
				t.Errorf("first completion notification did not include new quota: %+v", acc)
			}
			other, _ := m.Get(second)
			if other.QuotaRefresh != QuotaRefreshWaiting && other.QuotaRefresh != QuotaRefreshRunning {
				t.Errorf("second account state at first completion = %q", other.QuotaRefresh)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	first = createTestAccountWithToken(t, m, "first@example.com", "a", "r", now.Add(time.Hour))
	second = createTestAccountWithToken(t, m, "second@example.com", "b", "r", now.Add(time.Hour))
	endFirst := m.QuotaUse(first)
	defer endFirst()
	endSecond := m.QuotaUse(second)
	defer endSecond()

	if err := m.RefreshRecentQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{QuotaRefreshWaiting, QuotaRefreshRunning, QuotaRefreshIdle}
	for _, id := range []string{first, second} {
		if got := states[id]; !slices.Equal(got, want) {
			t.Errorf("account %s states = %q, want %q", id, got, want)
		}
	}
}

func TestQuotaRefreshStatesProbeResults(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"failure", errors.New("probe failed"), QuotaRefreshFailed},
		{"no process", ErrNoQuotaProcess, QuotaRefreshIdle},
		{"timeout", context.DeadlineExceeded, QuotaRefreshIdle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m *Manager
			var states []string
			now := time.Now()
			var err error
			m, err = NewManager(Options{
				DataDir: t.TempDir(), HostHome: t.TempDir(),
				Now: func() time.Time { return now },
				QuotaProbe: func(context.Context, string, []string, []string, bool) (quota.Result, error) {
					return quota.Result{}, tc.err
				},
				OnQuotaChange: func(id string) {
					acc, _ := m.Get(id)
					states = append(states, acc.QuotaRefresh)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			id := createTestAccountWithToken(t, m, "account@example.com", "a", "r", time.Now().Add(time.Hour))
			wantErr := tc.err
			if errors.Is(wantErr, ErrNoQuotaProcess) {
				wantErr = nil
			}
			if err := m.refreshQuotaWithMode(context.Background(), id, false); !errors.Is(err, wantErr) {
				t.Fatalf("refresh error = %v, want %v", err, wantErr)
			}
			want := []string{QuotaRefreshRunning, tc.want}
			if !slices.Equal(states, want) {
				t.Errorf("states = %q, want %q", states, want)
			}
			if tc.want == QuotaRefreshFailed {
				states = nil
				if err := m.RefreshQuota(context.Background(), id); !errors.Is(err, wantErr) {
					t.Errorf("debounced refresh error = %v, want %v", err, wantErr)
				}
				if want := []string{QuotaRefreshIdle}; !slices.Equal(states, want) {
					t.Errorf("debounced states = %q, want %q", states, want)
				}
			}
		})
	}
}

func TestQuotaRefreshStatesCancelBatchDuringConcurrentProbe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	batchCtx, cancelBatch := context.WithCancel(ctx)
	defer cancelBatch()
	probeStarted := make(chan struct{})
	var m *Manager
	var second string
	var secondStates []string
	var err error
	m, err = NewManager(Options{
		DataDir: t.TempDir(), HostHome: t.TempDir(),
		QuotaProbe: func(ctx context.Context, _ string, _, _ []string, _ bool) (quota.Result, error) {
			close(probeStarted)
			<-ctx.Done()
			return mockQuotaResult(), nil
		},
		OnQuotaChange: func(id string) {
			if id == second {
				acc, _ := m.Get(id)
				secondStates = append(secondStates, acc.QuotaRefresh)
				if acc.QuotaRefresh == QuotaRefreshWaiting {
					cancelBatch()
				}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Hour)
	first := createTestAccountWithToken(t, m, "first@example.com", "a", "r", expiry)
	second = createTestAccountWithToken(t, m, "second@example.com", "b", "r", expiry)
	endFirst := m.QuotaUse(first)
	defer endFirst()
	endSecond := m.QuotaUse(second)
	defer endSecond()

	result := make(chan error, 1)
	go func() { result <- m.RefreshQuota(ctx, first) }()
	select {
	case <-probeStarted:
	case err := <-result:
		t.Fatalf("direct refresh exited before probing: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := m.RefreshRecentQuota(batchCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("batch refresh error = %v, want canceled", err)
	}
	if want := []string{QuotaRefreshWaiting, QuotaRefreshIdle}; !slices.Equal(secondStates, want) {
		t.Errorf("canceled account states = %q, want %q", secondStates, want)
	}
	acc, _ := m.Get(first)
	if acc.QuotaRefresh != QuotaRefreshRunning {
		t.Errorf("concurrent probe state = %q, want running", acc.QuotaRefresh)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("direct refresh error = %v, want canceled", err)
	}
	acc, _ = m.Get(first)
	if acc.QuotaRefresh != QuotaRefreshIdle || acc.QuotaReadAt != "" || acc.QuotaStale {
		t.Errorf("canceled probe changed quota or left a refresh state: %+v", acc)
	}
}

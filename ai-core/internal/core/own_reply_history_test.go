package core_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func TestEventRun_PostOutcome_SecondWorkflowRequestRetainsOwnReply(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		submitted  bool
		failed     bool
		echo       bool
		concurrent bool
		duringPost bool
	}{
		{name: "confirmed_without_echo", concurrent: true},
		{name: "submitted_without_echo", submitted: true, concurrent: true, duringPost: true},
		{name: "failed_without_echo", failed: true},
		{name: "numeric_own_echo_with_concurrent_input", echo: true, concurrent: true, submitted: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			requests := make(chan map[string]any, 2)
			release := make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			var runs atomic.Int64
			process := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					ProcessID int64          `json:"processId"`
					Arguments map[string]any `json:"arguments"`
				}
				if r.URL.Path != "/process-runs" || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&request) != nil || request.ProcessID != 50 {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				n := runs.Add(1)
				requests <- request.Arguments
				if n == 1 {
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				output := map[string]any{"reply": "", "silent": true}
				if n == 1 {
					output = map[string]any{"reply": "The first answer belongs to Gangolf.", "silent": false}
				}
				json.NewEncoder(w).Encode(map[string]any{
					"process": map[string]any{"id": 50, "name": "history-fixture", "hash": strings.Repeat("a", 64)},
					"status":  "completed", "output": output,
				})
			}))
			t.Cleanup(process.Close)
			f := newLiveRig(t, processor.NewProcess(process.URL, 50, processor.DefaultModel, process.Client()), nil)
			f.submission.Store(scenario.submitted)
			f.failPost.Store(scenario.failed)
			if scenario.duringPost {
				f.postGate = make(chan struct{})
			}
			f.push(t, "message.created", liveRow("1", "first trigger"))
			select {
			case <-requests:
			case <-time.After(4 * time.Second):
				t.Fatal("first workflow request did not arrive")
			}
			if scenario.duringPost {
				once.Do(func() { close(release) })
				select {
				case <-f.posted:
				case <-time.After(4 * time.Second):
					t.Fatal("first post did not arrive")
				}
			}
			if scenario.concurrent {
				f.push(t, "message.created", liveRow("2", "arrived while the first answer was generated"))
			}
			once.Do(func() { close(release) })
			if scenario.duringPost {
				close(f.postGate)
			}
			f.waitFence(t, 2)
			if scenario.echo {
				echo := liveRow("3", "The first answer belongs to Gangolf.")
				echo["user"] = map[string]string{"service": "Twitch", "serviceId": "900", "name": "RenamedBot"}
				f.push(t, "message.created", echo)
			}
			f.push(t, "message.created", liveRow("4", "second trigger"))
			var second map[string]any
			select {
			case second = <-requests:
			case <-time.After(4 * time.Second):
				t.Fatal("second workflow request did not arrive")
			}
			want := []string{"Mara: first trigger"}
			if scenario.concurrent {
				want = append(want, "Mara: arrived while the first answer was generated")
			}
			if !scenario.failed {
				want = append(want, "Gangolf (you): The first answer belongs to Gangolf.")
			}
			want = append(want, ">>> Mara: second trigger")
			wantArguments := map[string]any{"transcript": strings.Join(want, "\n"), "addressees": "Mara"}
			if !reflect.DeepEqual(second, wantArguments) {
				t.Fatalf("second request arguments=%v, want %v", second, wantArguments)
			}
		})
	}
}

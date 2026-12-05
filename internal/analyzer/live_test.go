//go:build live

package analyzer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/kube"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	mcpserver "github.com/dstekanov/alwayson-learn/internal/mcp/server"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/version"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

func TestLiveIssuePipeline(t *testing.T) {
	rig := startLive(t, 0.2, 0.5, 3*time.Second)
	high := rig.createEvent(t, "p05-high-a", "LearnHigh", "web-0", "synthetic high blast warning one", 2)
	rig.waitIssue(t, "web-0", "LearnHigh", func(iss issue.Issue) bool {
		return len(iss.Events) == 1 && maxSeries(iss) == 2
	})
	rig.updateSeries(t, high.Name, 4)
	rig.waitIssue(t, "web-0", "LearnHigh", func(iss issue.Issue) bool {
		return len(iss.Events) == 2 && maxSeries(iss) == 4
	})
	occurrences := len(rig.issue(t, "web-0", "LearnHigh").Events)
	rig.updateSeries(t, high.Name, 2)
	time.Sleep(4 * time.Second)
	afterStale := rig.issue(t, "web-0", "LearnHigh")
	if len(afterStale.Events) != occurrences || maxSeries(afterStale) != 4 {
		t.Fatalf("stale series changed the issue: %+v", afterStale.Events)
	}

	other := rig.createEvent(t, "p05-high-b", "LearnHigh", "web-0", "synthetic high blast warning two", 2)
	rig.waitIssue(t, "web-0", "LearnHigh", func(iss issue.Issue) bool {
		return len(iss.Events) == 3
	})
	rig.createEvent(t, "p05-web", "LearnEdge", "web", "synthetic warning at the warning threshold", 2)
	rig.waitIssue(t, "web", "LearnEdge", func(iss issue.Issue) bool {
		return iss.Severity == issue.Warning
	})
	low := rig.createEvent(t, "p05-pay", "LearnLow", "payments", "synthetic warning below the warning threshold", 2)
	rig.waitEvent(t, string(low.UID), func(rec observe.EventRecord) bool {
		return rec.Outcome == "remembered" && rec.Service == "payments"
	})
	if _, ok := findIssue(rig.pipeline.Store(), "payments", "LearnLow"); ok {
		t.Fatal("payments opened an issue")
	}

	opened := rig.issue(t, "web-0", "LearnHigh")
	if opened.Severity != issue.Warning || opened.Memory != issue.MemoryStored || opened.Ref() == "" {
		t.Fatalf("web-0 issue = %+v", opened)
	}
	if !rig.factExists(t, string(high.UID)) || !rig.factExists(t, string(other.UID)) {
		t.Fatal("a high-blast fact note is missing")
	}
	if !rig.issueNoteExists(t, opened, string(high.UID)) || !rig.issueNoteExists(t, opened, string(other.UID)) {
		t.Fatal("issue note is missing for an evidence uid")
	}
	if rig.issueNoteExists(t, issue.Issue{ID: opened.ID, Process: "other-process", Workspace: opened.Workspace, Cluster: opened.Cluster}, string(high.UID)) {
		t.Fatal("another process id matched this issue note")
	}

	body := rig.call(t, "get_issues", map[string]any{"limit": 1})
	t.Logf("get_issues page 1 = %s", mustJSON(body))
	if body["total"] != float64(2) || body["next_offset"] != float64(1) {
		t.Fatalf("page 1 = %+v", body)
	}
	next := rig.call(t, "get_issues", map[string]any{"limit": 1, "offset": 1})
	t.Logf("get_issues page 2 = %s", mustJSON(next))
	if next["total"] != float64(2) || next["next_offset"] != nil {
		t.Fatalf("page 2 = %+v", next)
	}
	firstID := body["issues"].([]any)[0].(map[string]any)["issue_id"]
	secondID := next["issues"].([]any)[0].(map[string]any)["issue_id"]
	if firstID == secondID {
		t.Fatal("both pages returned the same issue")
	}
	events := rig.call(t, "get_events", map[string]any{"service": []any{"web-0"}, "limit": 10})
	t.Logf("get_events web-0 = %s", mustJSON(events))
	services := rig.call(t, "get_services", map[string]any{"name": "web-0"})
	t.Logf("get_services web-0 = %s", mustJSON(services))
	if services["total"] != float64(1) {
		t.Fatalf("services = %+v", services)
	}
	svc := services["services"].([]any)[0].(map[string]any)
	if svc["blast_radius"] != 0.4 || svc["open_issue_count"] != float64(1) {
		t.Fatalf("web-0 service = %+v", svc)
	}
	pay := rig.call(t, "get_services", map[string]any{"name": "payments"})
	t.Logf("get_services payments = %s", mustJSON(pay))
	paySvc := pay["services"].([]any)[0].(map[string]any)
	if paySvc["blast_radius"] != 0.1 || paySvc["open_issue_count"] != float64(0) {
		t.Fatalf("payments = %+v", paySvc)
	}
	t.Logf("issue_ref=%s occurrences=%d series=%d memory=%s", opened.Ref(), len(opened.Events), maxSeries(opened), opened.Memory)
}

func TestLiveThresholdExperiment(t *testing.T) {
	rig := startLive(t, 0.2, 0.4, time.Minute)
	rig.createEvent(t, "p05-threshold", "LearnThreshold", "web-0", "synthetic warning with critical threshold 0.4", 2)
	iss := rig.waitIssue(t, "web-0", "LearnThreshold", func(iss issue.Issue) bool {
		return iss.Severity == issue.Critical
	})
	t.Logf("experiment issue_ref=%s severity=%s blast service=%s", iss.Ref(), iss.Severity, iss.Key.Service)
}

type liveRig struct {
	t         *testing.T
	ctx       context.Context
	kube      kubernetes.Interface
	ns        string
	workspace string
	cluster   string
	pipeline  *Analyzer
	xray      *xray.Client
	mcp       *mcpclient.Manager
	log       *lockedLog
}

func startLive(t *testing.T, warning, critical float64, dedupWindow time.Duration) *liveRig {
	t.Helper()
	raw := os.Getenv("ALWAYSON_XRAY_URL")
	if raw == "" {
		raw = "http://127.0.0.1:18086/mcp"
	}
	restCfg, cluster, err := kube.LoadRESTConfig(kube.Options{Context: "kind-alwayson-learn"})
	if err != nil {
		t.Fatal(err)
	}
	if cluster.Context != "kind-alwayson-learn" {
		t.Fatalf("context = %s", cluster.Context)
	}
	cs, err := kube.NewClientset(restCfg)
	if err != nil {
		t.Fatal(err)
	}
	logBuf := &lockedLog{}
	log := zerolog.New(logBuf).With().Timestamp().Logger()
	ctx, cancel := context.WithCancel(context.Background())
	issues := issue.NewStore()
	eventLog := observe.NewEventLog(0)
	services := observe.NewServiceCache(0)
	mcpSrv := mcpserver.New("127.0.0.1:0", version.Current(), log, mcpserver.Sources{
		Issues: issues, Events: eventLog, Services: services,
	})
	if err := mcpSrv.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	sessions := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "xray", URL: raw}}, log, mcpclient.Options{Timeout: 30 * time.Second})
	waitCtx, waitCancel := context.WithTimeout(ctx, 20*time.Second)
	sessions.Wait(waitCtx)
	waitCancel()
	if !sessions.HasServer("xray") {
		cancel()
		_ = sessions.Close()
		mcpSrv.Wait()
		t.Fatalf("x-ray did not connect: %s", logBuf.String())
	}
	client := xray.New(sessions, "xray", "catalog", "session", log)
	pipeline, err := New(Options{
		Client: client, Store: issues, Events: eventLog, Services: services,
		Workspace: cluster.Context, Cluster: cluster.Server,
		Warning: warning, Critical: critical,
	}, log)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	pipeline.Start(ctx)
	ctrl, err := controller.New(cs, controller.Options{
		Namespace: "alwayson-learn", SkipInfo: true, Dedup: true, DedupWindow: dedupWindow,
		Warnings: pipeline,
	}, log)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() { errCh <- ctrl.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-errCh:
		case <-time.After(15 * time.Second):
			t.Error("controller did not stop")
		}
		pipeline.Wait()
		_ = sessions.Close()
		mcpSrv.Wait()
	})
	waitForLog(t, logBuf, "event cache synced")
	probe := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: mcpSrv.URL()}}, log, mcpclient.Options{Timeout: 15 * time.Second})
	probeWait, probeCancel := context.WithTimeout(ctx, 15*time.Second)
	probe.Wait(probeWait)
	probeCancel()
	t.Cleanup(func() { _ = probe.Close() })
	t.Logf("workspace=%s cluster=%s process=%s mcp=%s xray=%s", cluster.Context, cluster.Server, pipeline.Process(), mcpSrv.URL(), raw)
	return &liveRig{
		t: t, ctx: ctx, kube: cs, ns: "alwayson-learn",
		workspace: cluster.Context, cluster: cluster.Server,
		pipeline: pipeline, xray: client, mcp: probe, log: logBuf,
	}
}

func (r *liveRig) createEvent(t *testing.T, name, reason, involved, note string, count int32) *eventsv1.Event {
	t.Helper()
	now := metav1.NowMicro()
	ev := &eventsv1.Event{
		ObjectMeta:          metav1.ObjectMeta{Name: name, Namespace: r.ns},
		EventTime:           now,
		ReportingController: "alwayson-learn.prompt05",
		ReportingInstance:   "prompt05",
		Action:              "Observe",
		Reason:              reason,
		Note:                note,
		Type:                corev1.EventTypeWarning,
		Regarding:           corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: r.ns, Name: involved},
		Series:              &eventsv1.EventSeries{Count: count, LastObservedTime: now},
	}
	created, err := r.kube.EventsV1().Events(r.ns).Create(r.ctx, ev, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create %s: %v\n%s", name, err, r.log.tail())
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = r.kube.EventsV1().Events(r.ns).Delete(cctx, name, metav1.DeleteOptions{})
	})
	t.Logf("created %s uid=%s series=%d", name, created.UID, count)
	return created
}

func (r *liveRig) updateSeries(t *testing.T, name string, count int32) {
	t.Helper()
	got, err := r.kube.EventsV1().Events(r.ns).Get(r.ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Series == nil {
		got.Series = &eventsv1.EventSeries{}
	}
	got.Series.Count = count
	got.Series.LastObservedTime = metav1.NowMicro()
	if _, err := r.kube.EventsV1().Events(r.ns).Update(r.ctx, got, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update %s series %d: %v", name, count, err)
	}
	t.Logf("updated %s series=%d", name, count)
}

func (r *liveRig) waitIssue(t *testing.T, service, reason string, ok func(issue.Issue) bool) issue.Issue {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		if iss, found := findIssue(r.pipeline.Store(), service, reason); found && ok(iss) {
			return iss
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s/%s\n%s", service, reason, r.log.tail())
	return issue.Issue{}
}

func (r *liveRig) waitEvent(t *testing.T, uid string, ok func(observe.EventRecord) bool) {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		for _, rec := range r.pipeline.events.List() {
			if rec.UID == uid && ok(rec) {
				return
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for event %s\n%s", uid, r.log.tail())
}

func (r *liveRig) issue(t *testing.T, service, reason string) issue.Issue {
	t.Helper()
	iss, ok := findIssue(r.pipeline.Store(), service, reason)
	if !ok {
		t.Fatalf("missing issue %s/%s", service, reason)
	}
	return iss
}

func (r *liveRig) factExists(t *testing.T, uid string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
	defer cancel()
	found, err := r.xray.EvidenceExists(ctx, r.workspace, r.cluster, uid)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (r *liveRig) issueNoteExists(t *testing.T, iss issue.Issue, uid string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
	defer cancel()
	found, err := r.xray.IssueNoteExists(ctx, iss.Process, iss.ID, r.workspace, r.cluster, uid)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (r *liveRig) call(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
	defer cancel()
	res, err := r.mcp.CallTool(ctx, "local", tool, args)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func findIssue(store *issue.Store, service, reason string) (issue.Issue, bool) {
	for _, iss := range store.List() {
		if iss.Key.Service == service && iss.Key.Reason == reason {
			return iss, true
		}
	}
	return issue.Issue{}, false
}

func maxSeries(iss issue.Issue) int32 {
	var max int32
	for _, ev := range iss.Events {
		if ev.Count > max {
			max = ev.Count
		}
	}
	return max
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(raw)
}

func waitForLog(t *testing.T, buf *lockedLog, needle string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), needle) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("log did not contain %q\n%s", needle, buf.tail())
}

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *lockedLog) tail() string {
	text := l.String()
	if len(text) > 4000 {
		return text[len(text)-4000:]
	}
	return text
}

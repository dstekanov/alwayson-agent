package reflection

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/dstekanov/alwayson-learn/internal/knowledge"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

// applyMemory writes only after the whole submission has been validated.
// The first uncertain or failed write stops the rest. An uncertain write is
// not sent again. Observed facts are not updated: the note type is reflection.
func (p *passRun) applyMemory(ctx context.Context, sub submission, evidence, services map[string]bool) {
	rec := p.rec
	if len(sub.Memory) == 0 {
		rec.WriteState = writeNone
		rec.Trajectory = append(rec.Trajectory, "write none")
		return
	}
	if p.r.deps.Memory == nil {
		rec.WriteState = writeFailed
		rec.ToolError = true
		rec.MemorySkipped = len(sub.Memory)
		rec.Trajectory = append(rec.Trajectory, "write skipped: memory is not configured")
		return
	}
	stop := false
	for i, op := range sub.Memory {
		if stop {
			rec.MemoryNotAttempted++
			rec.Trajectory = append(rec.Trajectory, "write not_attempted")
			continue
		}
		class, reason, err := p.writeOne(ctx, op, evidence, services)
		switch class {
		case "written":
			rec.MemoryWritten++
			rec.Trajectory = append(rec.Trajectory, "write written")
		case "omitted":
			rec.MemorySkipped++
			line := "write omitted"
			if reason != "" {
				line = "write omitted: " + reason
			}
			if reason == "bad_evidence" {
				gate := evidenceGate(op.Evidence, evidence)
				line += " " + gate.String()
				p.r.log.Info().
					Strs("proposed", gate.Proposed).
					Strs("allowed", gate.Allowed).
					Strs("missing", gate.Missing).
					Msg("reflection memory omitted: bad_evidence")
			}
			rec.Trajectory = append(rec.Trajectory, line)
		case "skipped":
			rec.MemorySkipped++
			rec.Trajectory = append(rec.Trajectory, "write skipped")
			stop = true
		case "failed":
			rec.MemoryFailed++
			rec.Trajectory = append(rec.Trajectory, "write failed")
			stop = true
		default:
			rec.MemoryUncertain++
			rec.Trajectory = append(rec.Trajectory, "write uncertain")
			stop = true
			_ = err
		}
		if i == 0 && class != "written" && class != "omitted" && rec.MemoryWritten == 0 && !stop {
			stop = true
		}
	}
	switch {
	case rec.MemoryUncertain > 0:
		rec.WriteState = writeUncertain
	case rec.MemoryWritten > 0 && (rec.MemoryFailed > 0 || rec.MemorySkipped > 0 || rec.MemoryNotAttempted > 0):
		rec.WriteState = writePartial
	case rec.MemoryWritten == len(sub.Memory):
		rec.WriteState = writeOK
	case rec.MemoryWritten == 0 && rec.MemoryFailed == 0 && rec.MemoryUncertain == 0:
		rec.WriteState = writeNone
	default:
		rec.WriteState = writeFailed
	}
}

func (p *passRun) writeOne(ctx context.Context, op memoryOp, evidence, services map[string]bool) (string, string, error) {
	notes, err := p.r.deps.Memory.SearchMemory(ctx, "reflection", "type=reflection", 8)
	if err != nil {
		return "uncertain", "", err
	}
	dec := knowledge.Decide(notesFrom(notes), knowledge.Op{
		Op: op.Op, Key: op.Key, Target: op.Target, Kind: op.Kind, Statement: op.Statement,
		Service: op.Service, Evidence: op.Evidence, Reason: op.Reason, Check: op.Check, Confidence: op.Confidence,
	}, knowledge.Scope{
		Workspace: p.r.cfg.Workspace, Cluster: p.r.cfg.Cluster, Model: p.r.cfg.Model,
		Prompt: p.rec.PromptVersion, Hash: p.rec.PromptHash, Source: safeAttr(p.rec.PromptSource),
		Evidence: evidence, Services: services, Now: p.r.cfg.Now(),
	})
	if dec.Class != "written" || dec.Write == nil {
		return dec.Class, dec.Reason, nil
	}
	attrs, err := xray.FormatAttrs(dec.Write.Pairs)
	if err != nil {
		return "skipped", "", err
	}
	if _, err = p.r.deps.Memory.RememberOnce(ctx, dec.Write.Text, dec.Write.Title, attrs); err != nil {
		return classifyWrite(err), "", err
	}
	readBack, err := p.r.deps.Memory.SearchMemory(ctx, dec.Write.Key, "memory_key=reflection:"+dec.Write.Key, 8)
	if err != nil || !knowledge.Seen(notesFrom(readBack), *dec.Write) {
		return "uncertain", "", err
	}
	if forgetter, ok := p.r.deps.Memory.(derivedForget); ok {
		for _, qn := range dec.Write.Forget {
			if ferr := forgetter.ForgetDerived(ctx, qn, "reflection:"+dec.Write.Key); ferr != nil {
				p.rec.Trajectory = append(p.rec.Trajectory, "forget retained")
			}
		}
	}
	return "written", "", nil
}

// derivedForget removes one owned reflection note after its successor was read back.
type derivedForget interface {
	ForgetDerived(ctx context.Context, qn, memoryKey string) error
}

func classifyWrite(err error) string {
	if err == nil {
		return "written"
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "uncertain"
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return "uncertain"
	}
	if errors.Is(err, mcpclient.ErrNotConnected) || errors.Is(err, mcpclient.ErrToolFailed) {
		if errors.Is(err, mcpclient.ErrNotConnected) {
			return "skipped"
		}
		return "failed"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "not discovered"), strings.Contains(msg, "not configured"), strings.Contains(msg, "refusing to call"):
		return "skipped"
	case strings.Contains(msg, "remember wrote map"):
		return "failed"
	default:
		return "uncertain"
	}
}

func safeAttr(value string) string {
	if strings.ContainsAny(value, "=,") {
		return ""
	}
	return value
}

// evidenceGate compares model-proposed evidence ids to the pass allow-list.
// Statement text is never included. Used only for bad_evidence diagnostics.
type evidenceGateView struct {
	Proposed []string
	Allowed  []string
	Missing  []string
}

func evidenceGate(proposed []string, allow map[string]bool) evidenceGateView {
	allowed := make([]string, 0, len(allow))
	for id, ok := range allow {
		if ok && id != "" {
			allowed = append(allowed, id)
		}
	}
	sort.Strings(allowed)

	prop := make([]string, 0, len(proposed))
	missing := make([]string, 0, len(proposed))
	seenMiss := map[string]bool{}
	for _, id := range proposed {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		prop = append(prop, id)
		if !allow[id] && !seenMiss[id] {
			missing = append(missing, id)
			seenMiss[id] = true
		}
	}
	return evidenceGateView{Proposed: prop, Allowed: allowed, Missing: missing}
}

func (v evidenceGateView) String() string {
	return fmt.Sprintf("proposed=[%s] allowed=[%s] missing=[%s]",
		strings.Join(v.Proposed, ","),
		strings.Join(v.Allowed, ","),
		strings.Join(v.Missing, ","))
}

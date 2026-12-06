package reflection

import (
	"context"
	"errors"
	"net"
	"strings"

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
		class, err := p.writeOne(ctx, op, evidence, services)
		switch class {
		case "written":
			rec.MemoryWritten++
			rec.Trajectory = append(rec.Trajectory, "write written")
		case "omitted":
			rec.MemorySkipped++
			rec.Trajectory = append(rec.Trajectory, "write omitted")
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

func (p *passRun) writeOne(ctx context.Context, op memoryOp, evidence, services map[string]bool) (string, error) {
	if op.Op != "add" {
		return "omitted", nil
	}
	switch op.Kind {
	case "pattern", "theory", "question", "fact":
	default:
		return "omitted", nil
	}
	statement := strings.Join(strings.Fields(op.Statement), " ")
	if statement == "" || len(op.Evidence) == 0 {
		return "omitted", nil
	}
	seen := map[string]bool{}
	for _, id := range op.Evidence {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || !evidence[id] {
			return "omitted", nil
		}
		seen[id] = true
	}
	if op.Service != "" && !services[op.Service] {
		return "omitted", nil
	}
	text := op.Kind + ": " + statement
	titleID := op.Evidence[0]
	if op.Key != "" {
		titleID = op.Key
	}
	title := "reflection " + op.Kind + " " + titleID
	attrs, err := xray.FormatAttrs([][2]string{
		{"type", "reflection"},
		{"kind", op.Kind},
		{"workspace", p.r.cfg.Workspace},
		{"cluster", p.r.cfg.Cluster},
		{"evidence", strings.Join([]string(op.Evidence), " ")},
		{"source", "reflection"},
		{"model", p.r.cfg.Model},
		{"prompt_version", p.rec.PromptVersion},
		{"prompt_hash", p.rec.PromptHash},
		{"prompt_source", safeAttr(p.rec.PromptSource)},
		{"about", op.Service},
	})
	if err != nil {
		return "skipped", err
	}
	_, err = p.r.deps.Memory.RememberOnce(ctx, text, title, attrs)
	if err == nil {
		return "written", nil
	}
	return classifyWrite(err), err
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

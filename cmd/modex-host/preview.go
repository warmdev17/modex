package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/preview"
)

const previewListBudget = 1500 * time.Millisecond

func supervisorExcludedPorts() map[int]bool {
	raw := strings.TrimSpace(os.Getenv("MODEX_SUPERVISOR_PORT"))
	if raw == "" {
		return nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return nil
	}
	return map[int]bool{port: true}
}

func mergeExcludedPorts(base map[int]bool, dynamic func() []int) map[int]bool {
	var dyn []int
	if dynamic != nil {
		dyn = dynamic()
	}
	if len(base) == 0 && len(dyn) == 0 {
		return nil
	}
	out := make(map[int]bool, len(base)+len(dyn))
	for p, ok := range base {
		if ok {
			out[p] = true
		}
	}
	for _, p := range dyn {
		if p >= 1 && p <= 65535 {
			out[p] = true
		}
	}
	return out
}

func handlePreviewCommand(
	ctx context.Context,
	cwd string,
	convs *conversation.Store,
	reg *preview.MemoryRegistry,
	excludePorts map[int]bool,
	cmd bridge.Command,
) (any, error) {
	return handlePreviewCommandModeWithOrchestrator(ctx, cwd, convs, reg, excludePorts, nil, cmd, true)
}

func handlePreviewCommandWithOrchestrator(
	ctx context.Context,
	cwd string,
	convs *conversation.Store,
	reg *preview.MemoryRegistry,
	excludePorts map[int]bool,
	ao *accountsOrchestratorHost,
	cmd bridge.Command,
) (any, error) {
	return handlePreviewCommandModeWithOrchestrator(ctx, cwd, convs, reg, excludePorts, ao, cmd, true)
}

func handlePreviewCommandMode(
	ctx context.Context,
	cwd string,
	convs *conversation.Store,
	reg *preview.MemoryRegistry,
	excludePorts map[int]bool,
	cmd bridge.Command,
	allowScan bool,
) (any, error) {
	return handlePreviewCommandModeWithOrchestrator(ctx, cwd, convs, reg, excludePorts, nil, cmd, allowScan)
}

func handlePreviewCommandModeWithOrchestrator(
	ctx context.Context,
	cwd string,
	convs *conversation.Store,
	reg *preview.MemoryRegistry,
	excludePorts map[int]bool,
	ao *accountsOrchestratorHost,
	cmd bridge.Command,
	allowScan bool,
) (any, error) {
	if reg == nil {
		return nil, errors.New("preview registry is unavailable on this host")
	}
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, errors.New("params must be an object")
		}
	}
	allowed := map[string]bool{}
	switch cmd.Method {
	case "preview/list":
		allowed["workspace"] = true
		allowed["thread_id"] = true
	case "preview/register":
		allowed["url"] = true
		allowed["port"] = true
		allowed["label"] = true
		allowed["workspace"] = true
		allowed["thread_id"] = true
	case "preview/unregister":
		allowed["id"] = true
	default:
		return nil, errors.New("unsupported preview command")
	}
	for k := range p {
		if !allowed[k] {
			return nil, errors.New("unknown parameter")
		}
	}

	if cmd.Method == "preview/unregister" {
		var id string
		if json.Unmarshal(p["id"], &id) != nil || strings.TrimSpace(id) == "" || len(id) > 128 || strings.ContainsAny(id, "\r\n\x00") {
			return nil, errors.New("preview target id is required")
		}
		return map[string]any{"removed": reg.UnregisterWithStatus(id)}, nil
	}

	threadID := ""
	if raw, ok := p["thread_id"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &threadID) != nil || len(threadID) > 256 || strings.ContainsAny(threadID, "\r\n\x00") {
			return nil, errors.New("invalid thread_id")
		}
		threadID = strings.TrimSpace(threadID)
	}
	reqWorkspace := ""
	if raw, ok := p["workspace"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &reqWorkspace) != nil || len(reqWorkspace) > 32768 || strings.ContainsAny(reqWorkspace, "\r\n\x00") {
			return nil, errors.New("invalid workspace")
		}
		reqWorkspace = strings.TrimSpace(reqWorkspace)
		if reqWorkspace != "" && !filepath.IsAbs(reqWorkspace) {
			return nil, errors.New("workspace must be an absolute path")
		}
	}

	convID := ""
	convWorkspace := ""
	isOrchTarget := false
	if strings.HasPrefix(threadID, orchestratorThreadPrefix) {
		if ao == nil {
			return nil, errors.New("orchestrator preview unavailable")
		}
		_, orchWS, _, _, _, resolveErr := ao.ResolveOrchestratorTarget(threadID, reqWorkspace, false)
		if resolveErr != nil {
			return nil, resolveErr
		}
		isOrchTarget = true
		convID = threadID
		convWorkspace = orchWS
	} else if threadID != "" && convs != nil {
		if _, conv, ok := convs.ResolveThreadID(threadID); ok {
			convID = conv.ID
			convWorkspace = strings.TrimSpace(conv.Workspace)
		}
	}
	if !isOrchTarget && convWorkspace != "" && reqWorkspace != "" && !sameCanonicalWorkspace(convWorkspace, reqWorkspace) {
		return nil, errors.New("thread outside workspace")
	}
	effectiveWorkspace := convWorkspace
	if effectiveWorkspace == "" {
		effectiveWorkspace = reqWorkspace
	}
	if effectiveWorkspace == "" {
		effectiveWorkspace = strings.TrimSpace(cwd)
	}

	switch cmd.Method {
	case "preview/register":
		reqURL := ""
		if raw, ok := p["url"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &reqURL) != nil {
				return nil, errors.New("invalid url")
			}
		}
		reqPort := 0
		if raw, ok := p["port"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &reqPort) != nil || reqPort < 1 || reqPort > 65535 {
				return nil, errors.New("port must be 1..65535")
			}
		}
		reqLabel := ""
		if raw, ok := p["label"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &reqLabel) != nil || len(reqLabel) > 256 {
				return nil, errors.New("invalid label")
			}
		}
		target, err := reg.RegisterEndpoint(ctx, effectiveWorkspace, convID, reqURL, reqPort, reqLabel, excludePorts)
		if err != nil {
			return nil, err
		}
		return map[string]any{"target": target}, nil

	case "preview/list":
		listCtx, cancel := context.WithTimeout(ctx, previewListBudget)
		defer cancel()

		registered := reg.ListAll(effectiveWorkspace)
		if !allowScan {
			out := make([]preview.Target, 0, len(registered))
			for _, item := range registered {
				if !preview.IsExcludedPort(item.Port, excludePorts) {
					out = append(out, item)
				}
			}
			preview.SortTargets(out)
			if len(out) > preview.MaxTargets {
				out = out[:preview.MaxTargets]
			}
			return map[string]any{"targets": out}, nil
		}

		detected := preview.DiscoverLoopback(listCtx, effectiveWorkspace, excludePorts)
		detectedByPort := make(map[int]preview.Target, len(detected))
		for _, d := range detected {
			detectedByPort[d.Port] = d
		}

		var needProbe []preview.Target
		var probeDestIdx []int
		merged := make([]preview.Target, 0, len(registered)+len(detected))
		seenPorts := make(map[int]bool, len(registered))
		for _, item := range registered {
			if preview.IsExcludedPort(item.Port, excludePorts) {
				continue
			}
			if d, ok := detectedByPort[item.Port]; ok {
				item.Listening = true
				item.Host = d.Host
				item.URL = d.URL
				if item.Process == "" {
					item.Process = d.Process
				}
			} else {
				probeDestIdx = append(probeDestIdx, len(merged))
				needProbe = append(needProbe, item)
			}
			seenPorts[item.Port] = true
			merged = append(merged, item)
		}
		if len(needProbe) > 0 {
			probed := preview.ProbeTargetsParallel(listCtx, needProbe, 8)
			for i, dst := range probeDestIdx {
				merged[dst] = probed[i]
			}
		}
		for _, d := range detected {
			if seenPorts[d.Port] {
				continue
			}
			merged = append(merged, d)
		}
		preview.SortTargets(merged)
		if len(merged) > preview.MaxTargets {
			merged = merged[:preview.MaxTargets]
		}
		return map[string]any{"targets": merged}, nil
	}
	return nil, errors.New("unsupported preview command")
}

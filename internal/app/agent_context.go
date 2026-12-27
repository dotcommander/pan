package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dotcommander/pan/internal/agent"
	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/review"
)

type agentSource struct {
	Path        string
	Content     string
	Fingerprint string
}

func (a *AgentServeState) captureSources(ctx context.Context, snap analyze.Snapshot) error {
	sources := make(map[string]agentSource, len(snap.Files))
	redacted := make(map[string]bool)
	hashes := make(map[string]string, len(snap.Files))
	for _, file := range snap.Files {
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		if _, pathErr := agentSourcePath(a.root, file.Path); pathErr != nil {
			return pathErr
		}
		contents, ok := snap.Captured[file.Path]
		if !ok {
			return fmt.Errorf("capture %s: source unavailable", file.Path)
		}
		if int64(len(contents)) != file.Size {
			return fmt.Errorf("capture %s: size changed", file.Path)
		}
		fingerprint := agentContentFingerprint(contents)
		hashes[file.Path] = fingerprint
		if agentSecretSource(file.Path, contents) {
			redacted[file.Path] = true
			continue
		}
		sources[file.Path] = agentSource{Path: file.Path, Content: string(contents), Fingerprint: fingerprint}
	}
	// Live builds and validated cache loads both bracket their source reads
	// with stamp walks. Carry that receipt forward and reject intervening
	// metadata changes without reading admitted source a second time.
	cfg := a.service.sourceAnalysisConfig(ctx, a.root)
	verifiedStamps, err := analyze.Stamps(ctx, a.root, cfg)
	if err != nil {
		return err
	}
	if !agentSameStamps(snap.CapturedStamps, verifiedStamps) {
		return errors.New("source changed during session capture")
	}
	if err := snap.EnsureGoSyntax(ctx); err != nil {
		return err
	}
	a.snap = snap
	a.sources, a.redacted, a.hashes, a.stamps, a.fingerprint = sources, redacted, hashes, verifiedStamps, agentSourcesFingerprint(sources)
	return nil
}

// Context capture omits the whole file when source credential evidence is
// present. This also covers JSON keys and Go short declarations.
var agentSecretLiteral = regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret|token|password|passwd|pwd|client[_-]?secret|authorization)\b["']?\s*(?::=?|=)\s*\S|\bbearer\s+[a-z0-9._~+/-]+|-----BEGIN (?:RSA |DSA |EC |OPENSSH |PGP )?PRIVATE KEY-----|\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9_]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}_[A-Za-z0-9_]{20,}\b|\bsk-[A-Za-z0-9]{20,}\b|\bxox[baprs]-[A-Za-z0-9-]{20,}\b|\bAKIA[0-9A-Z]{16}\b`)

func agentSecretSource(path string, contents []byte) bool {
	base := strings.ToLower(filepath.Base(path))
	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.Contains(base, "secret") || strings.Contains(base, "credential") {
		return true
	}
	return agentSecretLiteral.Match(contents)
}

func agentSourcePath(root, relative string) (string, error) {
	path := filepath.Join(root, filepath.FromSlash(relative))
	resolved, err := filepath.Rel(root, path)
	if err != nil || resolved == ".." || len(resolved) > 2 && resolved[:3] == ".."+string(filepath.Separator) {
		return "", errors.New("unsafe source path")
	}
	return path, nil
}

func agentContentFingerprint(contents []byte) string {
	digest := sha256.Sum256(contents)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func agentSourcesFingerprint(sources map[string]agentSource) string {
	paths := make([]string, 0, len(sources))
	for path := range sources {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	hash := sha256.New()
	for _, path := range paths {
		_, _ = hash.Write([]byte(path))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write([]byte(sources[path].Fingerprint))
		_, _ = hash.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}

// AgentContext builds a bounded, AST-sliced, neighbor-aware packet carrying
// deterministic actionability and proof obligations for each selected target.
// Published maps and their values are immutable once published under a.mu.
func (a *AgentServeState) AgentContext(ctx context.Context, doc review.Document, rows []review.ReadItem, budget int) (agent.ContextPacket, error) {
	if doc.ReportID == "" || budget < 1 {
		return agent.ContextPacket{}, agent.ErrContextBudgetTooSmall
	}
	if budget > agent.MaxRequestBytes {
		return agent.ContextPacket{}, agent.ErrContextBudgetTooLarge
	}
	a.mu.Lock()
	snap, sources, redacted, hashes, fingerprint := a.snap, a.sources, a.redacted, a.hashes, a.fingerprint
	a.mu.Unlock()

	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return agent.ContextPacket{}, err
		}
		if _, ok := sources[row.Path]; !ok && !redacted[row.Path] {
			return agent.ContextPacket{}, agent.ErrStaleEvidence
		}
	}

	plans, resolutions := planContextComponents(ctx, snap, rows, sources, redacted)
	packet := agent.ContextPacket{
		Schema:      agent.ContextSchema,
		ReportID:    doc.ReportID,
		BudgetBytes: budget,
		Fingerprint: fingerprint,
		Targets:     make([]agent.ContextTarget, len(rows)),
		Omissions:   []string{},
	}
	for i, row := range rows {
		projected := row
		projected.ModelVerdict = nil
		actionability := review.ClassifyActionability(projected)
		obligation, err := review.BuildProofObligation(row)
		if err != nil {
			return agent.ContextPacket{}, err
		}
		packet.Targets[i] = agent.ContextTarget{
			EvidenceID:      row.EvidenceID,
			Path:            row.Path,
			Fingerprint:     hashes[row.Path],
			Actionability:   actionability,
			Caveat:          review.ClassifyCaveat(projected),
			ProofObligation: obligation,
			Resolution:      resolutions[i],
			Components:      []agent.ContextComponent{},
			Why:             row.Why,
		}
	}
	if _, ok := contextPacketFits(packet); !ok {
		return agent.ContextPacket{}, agent.ErrContextBudgetTooSmall
	}
	for _, plan := range plans {
		if err := ctx.Err(); err != nil {
			return agent.ContextPacket{}, err
		}
		packet = fitContextComponent(packet, plan)
	}
	converged, err := convergeContextPacketSize(packet)
	if err != nil || converged.UsedBytes > budget {
		return agent.ContextPacket{}, agent.ErrContextBudgetTooSmall
	}
	return converged, nil
}

// AgentVerify rejects evidence whose captured source has changed.
func (a *AgentServeState) AgentVerify(ctx context.Context, doc review.Document) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if doc.ReportID == "" || a.fingerprint == "" {
		return agent.ErrStaleEvidence
	}
	if !a.sourcesFresh(ctx) {
		return agent.ErrStaleEvidence
	}
	return nil
}

func (a *AgentServeState) sourcesFresh(ctx context.Context) bool {
	cfg := a.service.sourceAnalysisConfig(ctx, a.root)
	stamps, err := analyze.Stamps(ctx, a.root, cfg)
	if err != nil || !agentSameStamps(a.stamps, stamps) {
		return false
	}
	maxBytes := cfg.MaxFileBytes
	for path, fingerprint := range a.hashes {
		if ctx.Err() != nil {
			return false
		}
		limit := maxBytes
		if stamp, ok := a.stamps[path]; ok && stamp.Size >= 0 && stamp.Size < limit {
			limit = stamp.Size
		}
		contents, err := repo.ReadFile(a.root, path, limit)
		if err != nil || agentContentFingerprint(contents) != fingerprint {
			return false
		}
	}
	return true
}

func agentSameStamps(left, right map[string]analyze.FileStamp) bool {
	if len(left) != len(right) {
		return false
	}
	for path, stamp := range left {
		if other, ok := right[path]; !ok || other != stamp {
			return false
		}
	}
	return true
}

package handlers

import (
	"context"
	"crypto/subtle"
	"errors"
	"strconv"
	"strings"

	"api-trade/services/analysisv3"
	"api-trade/services/bitget"
	"github.com/gofiber/fiber/v3"
)

type AnalysisV3Handler struct {
	Service  *analysisv3.Service
	Executor interface {
		Execute(context.Context, []*analysisv3.Analysis) []bitget.Execution
	}
	AutomationToken string
}

func v3Error(c fiber.Ctx, err error) error {
	var typed *analysisv3.Error
	if errors.As(err, &typed) {
		return c.Status(typed.Status).JSON(fiber.Map{"error": typed.Code, "message": typed.Message})
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return c.Status(504).JSON(fiber.Map{"error": "DEADLINE_EXCEEDED", "message": "analysis deadline exceeded"})
	}
	return c.Status(502).JSON(fiber.Map{"error": "ANALYSIS_UNAVAILABLE", "message": "analysis unavailable"})
}

func (h *AnalysisV3Handler) Analyze(c fiber.Ctx) error {
	a, err := h.Service.Analyze(c.Context(), c.Params("symbol"), strings.ToLower(strings.TrimSpace(c.Query("timeframe", "1h"))))
	if err != nil {
		return v3Error(c, err)
	}
	return c.JSON(a)
}

func (h *AnalysisV3Handler) Scan(c fiber.Ctx) error {
	options, err := scanOptions(c)
	if err != nil {
		return err
	}
	out, err := h.Service.Scan(c.Context(), options)
	if err != nil {
		return v3Error(c, err)
	}
	return c.JSON(out)
}

func scanOptions(c fiber.Ctx) (analysisv3.ScanOptions, error) {
	return scanOptionsWithMinStrength(c, "30")
}

func scanOptionsWithMinStrength(c fiber.Ctx, minStrengthDefault string) (analysisv3.ScanOptions, error) {
	options := analysisv3.ScanOptions{Timeframe: strings.ToLower(strings.TrimSpace(c.Query("timeframe", "1h"))), SignalMode: strings.ToLower(c.Query("signal_mode", "all")), SortBy: strings.ToLower(c.Query("sort_by", "strength")), Universe: strings.ToLower(strings.TrimSpace(c.Query("universe", "popular")))}
	for name, field := range map[string]struct {
		value    *int
		fallback string
	}{"universe_limit": {&options.UniverseLimit, "40"}, "top": {&options.Top, "10"}, "min_strength": {&options.MinStrength, minStrengthDefault}} {
		v, err := strconv.Atoi(c.Query(name, field.fallback))
		if err != nil {
			return options, c.Status(400).JSON(fiber.Map{"error": "INVALID_QUERY", "message": name + " must be an integer"})
		}
		*field.value = v
	}
	return options, nil
}

func (h *AnalysisV3Handler) authorizeExecution(c fiber.Ctx) bool {
	if h.Executor == nil || h.AutomationToken == "" {
		_ = c.Status(503).JSON(fiber.Map{"error": "EXECUTION_DISABLED", "message": "Bitget futures execution is not enabled"})
		return false
	}
	const prefix = "Bearer "
	header := c.Get("Authorization")
	if !strings.HasPrefix(header, prefix) {
		_ = c.Status(401).JSON(fiber.Map{"error": "UNAUTHORIZED", "message": "valid bearer token required"})
		return false
	}
	provided := strings.TrimPrefix(header, prefix)
	if len(provided) != len(h.AutomationToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(h.AutomationToken)) != 1 {
		_ = c.Status(401).JSON(fiber.Map{"error": "UNAUTHORIZED", "message": "valid bearer token required"})
		return false
	}
	return true
}

func (h *AnalysisV3Handler) prepareCandidates(ctx context.Context, candidates []*analysisv3.Analysis) []*analysisv3.Analysis {
	ready := make([]*analysisv3.Analysis, 0, len(candidates))
	for _, candidate := range candidates {
		ready = append(ready, h.Service.PrepareExecution(ctx, candidate))
	}
	return ready
}

func (h *AnalysisV3Handler) ExecuteScan(c fiber.Ctx) error {
	if !h.authorizeExecution(c) {
		return nil
	}
	options, err := scanOptionsWithMinStrength(c, strconv.Itoa(analysisv3.MinExecuteStrength))
	if err != nil {
		return err
	}
	if options.MinStrength < analysisv3.MinExecuteStrength {
		options.MinStrength = analysisv3.MinExecuteStrength
	}
	options.ForExecution = true
	out, err := h.Service.Scan(c.Context(), options)
	if err != nil {
		return v3Error(c, err)
	}
	if out.Partial && out.Scanned == 0 {
		return c.Status(503).JSON(fiber.Map{"error": "PARTIAL_SCAN", "message": "partial scans cannot trigger execution", "scan": out})
	}
	candidates := h.prepareCandidates(c.Context(), out.Candidates)
	return c.JSON(fiber.Map{
		"scan": out, "executions": h.Executor.Execute(c.Context(), candidates),
	})
}

func (h *AnalysisV3Handler) ExecuteSymbol(c fiber.Ctx) error {
	if !h.authorizeExecution(c) {
		return nil
	}
	a, err := h.Service.Analyze(c.Context(), c.Params("symbol"), strings.ToLower(strings.TrimSpace(c.Query("timeframe", "1h"))))
	if err != nil {
		return v3Error(c, err)
	}
	ready := h.Service.PrepareExecution(c.Context(), a)
	if ready.Strength < analysisv3.MinExecuteStrength {
		return c.JSON(fiber.Map{
			"analysis": ready,
			"executions": []bitget.Execution{{
				AnalysisID: ready.ID, Symbol: ready.Instrument.Symbol, Status: "rejected", Reason: "below_min_strength",
			}},
		})
	}
	return c.JSON(fiber.Map{
		"analysis": ready, "executions": h.Executor.Execute(c.Context(), []*analysisv3.Analysis{ready}),
	})
}

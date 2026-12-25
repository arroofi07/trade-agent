package handlers

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"api-trade/services/analysisv3"
	"github.com/gofiber/fiber/v3"
)

type AnalysisV3Handler struct{ Service *analysisv3.Service }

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
	options := analysisv3.ScanOptions{Timeframe: strings.ToLower(strings.TrimSpace(c.Query("timeframe", "1h"))), SignalMode: strings.ToLower(c.Query("signal_mode", "all")), SortBy: strings.ToLower(c.Query("sort_by", "strength"))}
	for name, field := range map[string]struct {
		value    *int
		fallback string
	}{"universe_limit": {&options.UniverseLimit, "20"}, "top": {&options.Top, "5"}, "min_strength": {&options.MinStrength, "30"}} {
		v, err := strconv.Atoi(c.Query(name, field.fallback))
		if err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "INVALID_QUERY", "message": name + " must be an integer"})
		}
		*field.value = v
	}
	out, err := h.Service.Scan(c.Context(), options)
	if err != nil {
		return v3Error(c, err)
	}
	return c.JSON(out)
}

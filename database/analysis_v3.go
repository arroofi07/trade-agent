package database

import (
	"context"
	"encoding/json"
	"errors"

	"api-trade/models"
	"api-trade/services/analysisv3"
	"gorm.io/gorm"
)

type V3Store struct{ DB *gorm.DB }

func (s V3Store) Save(ctx context.Context, a *analysisv3.Analysis) error {
	if s.DB == nil {
		return errors.New("snapshot database unavailable")
	}
	payload, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.DB.WithContext(ctx).Create(&models.AnalysisSnapshotV3{ID: a.ID, Symbol: a.Instrument.Symbol, Timeframe: a.Timeframe, StrategyVersion: a.StrategyVersion, PromptVersion: a.PromptVersion, AsOf: a.AsOf, Payload: string(payload)}).Error
}

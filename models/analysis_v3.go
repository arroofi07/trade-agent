package models

import "time"

// AnalysisSnapshotV3 cannot be consumed by the legacy outcome/calibration queries.
type AnalysisSnapshotV3 struct {
	ID              string    `gorm:"primaryKey;size:36"`
	Symbol          string    `gorm:"not null;index;size:40"`
	Timeframe       string    `gorm:"not null;size:10"`
	StrategyVersion string    `gorm:"not null;size:40"`
	PromptVersion   string    `gorm:"not null;size:40"`
	AsOf            time.Time `gorm:"not null;index"`
	Payload         string    `gorm:"not null;type:jsonb"`
	CreatedAt       time.Time
}

func (AnalysisSnapshotV3) TableName() string { return "analysis_snapshots_v3" }

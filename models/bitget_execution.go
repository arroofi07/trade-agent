package models

import "time"

type BitgetExecution struct {
	ClientOID       string `gorm:"primaryKey;size:32"`
	AnalysisID      string `gorm:"not null;index;size:36"`
	Symbol          string `gorm:"not null;index;size:40"`
	Status          string `gorm:"not null;size:20"`
	ExchangeOrderID string `gorm:"size:64"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (BitgetExecution) TableName() string { return "bitget_executions" }

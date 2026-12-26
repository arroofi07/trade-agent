package database

import (
	"context"
	"errors"

	"api-trade/models"
	"api-trade/services/bitget"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type BitgetJournal struct{ DB *gorm.DB }

func (j BitgetJournal) Reserve(ctx context.Context, record bitget.ExecutionRecord) (bool, error) {
	if j.DB == nil {
		return false, errors.New("execution database is unavailable")
	}
	row := models.BitgetExecution{
		ClientOID: record.ClientOID, AnalysisID: record.AnalysisID,
		Symbol: record.Symbol, Status: record.Status,
	}
	result := j.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	return result.RowsAffected == 1, result.Error
}

func (j BitgetJournal) Update(ctx context.Context, record bitget.ExecutionRecord) error {
	if j.DB == nil {
		return errors.New("execution database is unavailable")
	}
	result := j.DB.WithContext(ctx).Model(&models.BitgetExecution{}).
		Where("client_oid = ?", record.ClientOID).
		Updates(map[string]any{"status": record.Status, "exchange_order_id": record.ExchangeOrderID})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("execution journal record missing")
	}
	return nil
}

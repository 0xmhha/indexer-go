package app

import (
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/features/records"
)

// initRecords serves the declared tables (refactoring plan R6-1) when the
// records feature is enabled: the plan compiled from features.records is kept
// on the App, whose service hands it to the GraphQL extension.
func (a *App) initRecords() error {
	if !a.featureOverrides()[records.Name] {
		return nil
	}
	plan, err := records.Settings(a.config.FeatureSettings)
	if err != nil {
		return err
	}
	a.tables = &records.Tables{Plan: plan}
	a.logger.Info("Declared tables", zap.Int("tables", len(plan.Tables)), zap.Int("contracts", len(plan.Addresses())))
	return nil
}

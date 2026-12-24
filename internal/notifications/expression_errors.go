package notifications

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/events"
)

// maxExpressionErrors is how many consecutive evaluation errors disable a
// setting.
const maxExpressionErrors = 10

// StreamError tells a setting's owner that its expressions failed on an
// event (StreamMessage.SettingID, Block, Error); Disabled is set on the
// error that disabled the setting.
const StreamError = "error"

var (
	expressionEvaluations = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "indexer_notification_expression_evaluations_total",
		Help: "Evaluations of notification setting expressions by result: notify, skip (condition false) or error",
	}, []string{"result"})
	expressionSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "indexer_notification_expression_seconds",
		Help:    "Time to evaluate one setting's expressions for one event",
		Buckets: []float64{1e-6, 5e-6, 1e-5, 5e-5, 1e-4, 5e-4, 1e-3, 1e-2},
	})
	settingsDisabledByErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "indexer_notification_settings_disabled_total",
		Help: "Notification settings disabled after consecutive expression errors",
	})
)

// SetChainID sets the indexed chain's id: notifications carry it
// (payload.chain_id) and expressions read it (chain.id).
func (s *NotificationService) SetChainID(id uint64) { s.chainID.Store(id) }

// expressionOutcome is how a setting's expressions ended on one event.
type expressionOutcome struct {
	evaluated bool   // false for a setting without expressions
	block     uint64 // the event's
	err       error
}

// applyExpressions evaluates a setting's condition and payload for an
// event: whether to notify, with the payload's value set on n. An
// evaluation error notifies nothing and never stops other settings or holds
// back the change stream; settleExpressions counts and reports it.
func (s *NotificationService) applyExpressions(setting *NotificationSetting, event events.Event, n *Notification) (bool, expressionOutcome) {
	if setting.Condition == "" && setting.Payload == "" {
		return true, expressionOutcome{}
	}
	if _, reorg := event.(*events.ReorgEvent); reorg {
		return true, expressionOutcome{} // a reorganization is notified as it is
	}
	outcome := expressionOutcome{evaluated: true, block: n.Payload.BlockNumber}
	start := time.Now()
	notify, result, err := s.evaluateExpressions(setting, event, n)
	expressionSeconds.Observe(time.Since(start).Seconds())
	if err != nil {
		expressionEvaluations.WithLabelValues("error").Inc()
		outcome.err = err
		return false, outcome
	}
	if !notify {
		expressionEvaluations.WithLabelValues("skip").Inc()
		return false, outcome
	}
	expressionEvaluations.WithLabelValues("notify").Inc()
	n.Payload.Result = result
	return true, outcome
}

// settleExpressions counts and reports the outcome of a draft's expressions
// and reports whether it disabled the setting. Call it once per event and
// setting, in the order of the events: only consecutive errors disable.
func (s *NotificationService) settleExpressions(ctx context.Context, d *draft) bool {
	if !d.expression.evaluated {
		return false
	}
	if d.expression.err != nil {
		return s.expressionFailed(ctx, d.setting, d.expression.block, d.expression.err)
	}
	s.exprMu.Lock()
	delete(s.exprErrors, d.setting.ID)
	s.exprMu.Unlock()
	return false
}

func (s *NotificationService) evaluateExpressions(setting *NotificationSetting, event events.Event, n *Notification) (bool, []byte, error) {
	x, err := compileExpressions(setting)
	if err != nil || x == nil {
		return x == nil && err == nil, nil, err
	}
	return x.evaluate(x.activation(s.chainID.Load(), event, n.Payload.Decoded))
}

// expressionFailed counts a setting's evaluation error, tells its owner
// over the stream, and disables the setting after maxExpressionErrors
// consecutive errors. It reports whether it did.
func (s *NotificationService) expressionFailed(ctx context.Context, setting *NotificationSetting, block uint64, evalErr error) bool {
	s.exprMu.Lock()
	s.exprErrors[setting.ID]++
	count := s.exprErrors[setting.ID]
	disable := count >= maxExpressionErrors
	if disable {
		delete(s.exprErrors, setting.ID)
	}
	s.exprMu.Unlock()

	s.logger.Warn("notification expression failed",
		zap.String("setting_id", setting.ID), zap.Uint64("block", block), zap.Int("consecutive", count), zap.Error(evalErr))
	if disable {
		if err := s.disableSetting(ctx, setting.ID); err != nil {
			s.logger.Error("failed to disable a setting after expression errors", zap.String("setting_id", setting.ID), zap.Error(err))
			disable = false
		} else {
			settingsDisabledByErrors.Inc()
			s.logger.Warn("notification setting disabled after consecutive expression errors",
				zap.String("setting_id", setting.ID), zap.Int("errors", maxExpressionErrors))
		}
	}
	if setting.Owner != "" {
		_, _ = s.streams.sendJSON(setting.Owner, &StreamMessage{Type: StreamError, SettingID: setting.ID, Block: block,
			Error: evalErr.Error(), Disabled: disable})
	}
	return disable
}

// disableSetting stores a setting as disabled.
func (s *NotificationService) disableSetting(ctx context.Context, id string) error {
	st, err := s.storage.GetSetting(ctx, id)
	if err != nil {
		return err
	}
	if st == nil {
		return nil
	}
	st.Enabled = false
	st.UpdatedAt = time.Now()
	if err := s.storage.SaveSetting(ctx, st); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings[id] = st
	s.countFast()
	s.mu.Unlock()
	return nil
}

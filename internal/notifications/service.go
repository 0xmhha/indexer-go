package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/stream"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/internal/recovered"
)

// Service defines the notification service interface.
type Service interface {
	// Start starts the notification service.
	Start(ctx context.Context) error

	// Stop gracefully stops the notification service.
	Stop(ctx context.Context) error

	// Settings management
	CreateSetting(ctx context.Context, setting *NotificationSetting) (*NotificationSetting, error)
	UpdateSetting(ctx context.Context, setting *NotificationSetting) (*NotificationSetting, error)
	DeleteSetting(ctx context.Context, id string) error
	GetSetting(ctx context.Context, id string) (*NotificationSetting, error)
	ListSettings(ctx context.Context, filter *SettingsFilter) ([]*NotificationSetting, error)

	// Notification operations
	GetNotification(ctx context.Context, id string) (*Notification, error)
	ListNotifications(ctx context.Context, filter *NotificationsFilter) ([]*Notification, error)
	RetryNotification(ctx context.Context, id string) error
	CancelNotification(ctx context.Context, id string) error

	// Statistics
	GetStats(ctx context.Context, settingID string) (*NotificationStats, error)
	GetDeliveryHistory(ctx context.Context, notificationID string) ([]*DeliveryHistory, error)

	// Testing
	TestSetting(ctx context.Context, id string) (*DeliveryResult, error)
}

// SettingsFilter for listing notification settings.
type SettingsFilter struct {
	Types      []NotificationType
	EventTypes []EventType
	Enabled    *bool
	Limit      int
	Offset     int
}

// NotificationsFilter for listing notifications.
type NotificationsFilter struct {
	SettingID  string
	Status     []DeliveryStatus
	EventTypes []EventType
	FromTime   *time.Time
	ToTime     *time.Time
	Limit      int
	Offset     int
}

// Storage defines the notification storage interface.
type Storage interface {
	// Settings
	SaveSetting(ctx context.Context, setting *NotificationSetting) error
	GetSetting(ctx context.Context, id string) (*NotificationSetting, error)
	DeleteSetting(ctx context.Context, id string) error
	ListSettings(ctx context.Context, filter *SettingsFilter) ([]*NotificationSetting, error)

	// Notifications
	SaveNotification(ctx context.Context, notification *Notification) error
	GetNotification(ctx context.Context, id string) (*Notification, error)
	UpdateNotificationStatus(ctx context.Context, id string, status DeliveryStatus, err string) error
	ListNotifications(ctx context.Context, filter *NotificationsFilter) ([]*Notification, error)
	GetPendingNotifications(ctx context.Context, limit int) ([]*Notification, error)

	// UpdateNotification stores a notification's delivery state (status,
	// error, retry count, next retry, sent time) and moves its status and
	// pending index entries.
	UpdateNotification(ctx context.Context, notification *Notification) error

	// History
	SaveDeliveryHistory(ctx context.Context, history *DeliveryHistory) error
	GetDeliveryHistory(ctx context.Context, notificationID string) ([]*DeliveryHistory, error)

	// Stats
	GetStats(ctx context.Context, settingID string) (*NotificationStats, error)
	IncrementStats(ctx context.Context, settingID string, success bool, deliveryMs int64) error

	// Cleanup
	CleanupOldHistory(ctx context.Context, before time.Time) (int64, error)
}

// Handler defines the interface for notification delivery handlers.
type Handler interface {
	Type() NotificationType
	Deliver(ctx context.Context, notification *Notification, setting *NotificationSetting) (*DeliveryResult, error)
	Validate(setting *NotificationSetting) error
}

// NotificationService implements the Service interface.
type NotificationService struct {
	config   *Config
	storage  Storage
	eventBus *events.EventBus
	logger   *zap.Logger

	handlers map[NotificationType]Handler
	queue    chan *Notification

	mu       sync.RWMutex
	settings map[string]*NotificationSetting
	running  bool
	ctx      context.Context
	cancel   context.CancelFunc
	// workCtx is the context of deliveries: Stop cancels ctx first, so no
	// new work starts, lets deliveries under way finish and record their
	// status, and cancels workCtx only when its own deadline passes (a
	// delivery cut off before its status is recorded is sent again later).
	workCtx    context.Context
	workCancel context.CancelFunc
	wg         sync.WaitGroup

	eventSub *events.Subscription

	// fastPath creates the notifications of fast settings (fast.go).
	fastPath fastState

	// streams are the stream connections by owner (streams.go).
	streams *Streams

	// limits cap deliveries per destination (destination_limit.go).
	limits *destinationLimits

	// chainID is the indexed chain's id (SetChainID), 0 until known.
	chainID atomic.Uint64

	// exprErrors counts each setting's consecutive expression errors
	// (expression_errors.go).
	exprMu     sync.Mutex
	exprErrors map[string]int

	// bodies reads the bodies of version 2 payloads (SetBodyReader).
	bodies BodyReader
	// deliveredSeq is the last change stream sequence whose chunk was
	// delivered, and settled each setting's last sequence whose expression
	// outcome was counted in the chunk being delivered; only the goroutine
	// that handles batches uses them.
	deliveredSeq uint64
	settled      map[string]uint64

	// stream is the change stream the service consumes as group (R3-5);
	// nil consumes the event bus instead.
	stream      stream.Bus
	streamGroup string

	// inflight are the notifications in the queue or being delivered, so
	// the retry processor does not queue them again.
	inflightMu sync.Mutex
	inflight   map[string]bool

	// cancelMu keeps a cancel from landing between a delivery's read of the
	// stored state and its write: deliveries share it, CancelNotification
	// takes it alone.
	cancelMu sync.RWMutex

	// nonTokenTransfer are contracts whose Transfer logs are not token
	// transfers (a native coin exposed as a token contract).
	nonTokenTransfer map[common.Address]bool
}

// SetNonTokenTransferContracts names contracts whose Transfer logs are not
// token transfers, such as a native coin exposed as a token contract.
func (s *NotificationService) SetNonTokenTransferContracts(addrs ...common.Address) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nonTokenTransfer = make(map[common.Address]bool, len(addrs))
	for _, a := range addrs {
		s.nonTokenTransfer[a] = true
	}
}

// transferSig is the topic of ERC-20 and ERC-721 Transfer events.
var transferSig = crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)"))

// eventKinds returns the notification event types an event belongs to,
// most specific last: a transaction without a recipient is also a
// contract creation, and an ERC-20 (3 topics) or ERC-721 (4 topics)
// Transfer log, except from a SetNonTokenTransferContracts contract, also a
// token transfer.
func (s *NotificationService) eventKinds(event events.Event) []EventType {
	kinds := []EventType{s.convertEventType(event.Type())}
	switch e := event.(type) {
	case *events.TransactionEvent:
		if e.To == nil {
			kinds = append(kinds, EventTypeContractCreation)
		}
	case *events.LogEvent:
		if l := e.Log; l != nil && (len(l.Topics) == 3 || len(l.Topics) == 4) && l.Topics[0] == transferSig {
			s.mu.RLock()
			excluded := s.nonTokenTransfer[l.Address]
			s.mu.RUnlock()
			if !excluded {
				kinds = append(kinds, EventTypeTokenTransfer)
			}
		}
	}
	return kinds
}

// NewService creates a new notification service.
func NewService(
	config *Config,
	storage Storage,
	eventBus *events.EventBus,
	logger *zap.Logger,
) *NotificationService {
	if config == nil {
		config = DefaultConfig()
	}

	s := &NotificationService{
		config:   config,
		storage:  storage,
		eventBus: eventBus,
		logger:   logger.Named("notifications"),
		handlers: make(map[NotificationType]Handler),
		queue:    make(chan *Notification, config.Queue.BufferSize),
		settings: make(map[string]*NotificationSetting),
		inflight: make(map[string]bool),
		fastPath: fastState{queue: make(chan fastBlock, fastQueueBlocks)},
		streams:  NewStreams(config.MaxStreamsPerOwner),
		limits:   newDestinationLimits(config.DestinationRateLimit, config.DestinationBurst),

		exprErrors: map[string]int{},
		settled:    map[string]uint64{},
	}
	s.handlers[NotificationTypeStream] = &streamHandler{streams: s.streams, logger: s.logger}
	return s
}

// Streams are the stream connections the service sends stream settings'
// notifications to (served at /v1/subscriptions/stream).
func (s *NotificationService) Streams() *Streams { return s.streams }

// DefaultStreamGroup is the consumer group of the notification service.
const DefaultStreamGroup = "notifications"

// SetStream makes the service consume the change stream as group (empty:
// DefaultStreamGroup) instead of subscribing to the event bus (refactoring
// plan R3-5). Every event of an indexed block then leads to its
// notifications: they are stored, under an id derived from the setting and
// the event's sequence, before the service moves past the event, so a full
// queue or a restart loses none and a redelivered event creates none
// twice. A group that is new starts at the events committed from now on.
// Call it before Start.
func (s *NotificationService) SetStream(bus stream.Bus, group string) error {
	if group == "" {
		group = DefaultStreamGroup
	}
	if _, err := bus.Join(context.Background(), group, stream.StartLatest); err != nil {
		return fmt.Errorf("join change stream: %w", err)
	}
	s.stream, s.streamGroup = bus, group
	return nil
}

// RegisterHandler registers a notification handler.
func (s *NotificationService) RegisterHandler(handler Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[handler.Type()] = handler
	s.logger.Info("registered notification handler", zap.String("type", string(handler.Type())))
}

// Start starts the notification service.
func (s *NotificationService) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return fmt.Errorf("notification service already running")
	}
	s.running = true
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.workCtx, s.workCancel = context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Unlock()

	s.logger.Info("starting notification service")

	// Validate configuration
	if err := s.config.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// Load existing settings
	if err := s.loadSettings(s.ctx); err != nil {
		s.logger.Warn("failed to load notification settings", zap.Error(err))
	}

	// Start workers
	for i := 0; i < s.config.Queue.Workers; i++ {
		s.wg.Add(1)
		go s.worker(i)
	}

	// Consume the change stream, or subscribe to the event bus
	if s.stream != nil {
		s.wg.Add(1)
		go s.consumeStream()
	} else if s.eventBus != nil {
		if err := s.subscribeToEvents(); err != nil {
			s.logger.Error("failed to subscribe to events", zap.Error(err))
		}
	}

	// Fast path: notifications of fast settings before blocks are stored
	s.wg.Add(1)
	go s.fastProcessor()

	// Start retry processor
	s.wg.Add(1)
	go s.retryProcessor()

	// Start cleanup processor
	s.wg.Add(1)
	go s.cleanupProcessor()

	s.logger.Info("notification service started",
		zap.Int("workers", s.config.Queue.Workers),
		zap.Int("queue_size", s.config.Queue.BufferSize),
	)

	return nil
}

// Stop gracefully stops the notification service.
func (s *NotificationService) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	s.running = false
	s.mu.Unlock()

	s.logger.Info("stopping notification service")

	// Cancel context
	s.cancel()

	// Unsubscribe from events
	if s.eventSub != nil && s.eventBus != nil {
		s.eventBus.Unsubscribe(s.eventSub.ID)
	}

	// Wait for workers with timeout
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		s.logger.Info("notification service stopped gracefully")
	case <-ctx.Done():
		s.logger.Warn("notification service stop timed out; cancelling deliveries under way")
	}
	s.workCancel()

	return nil
}

// loadSettings loads all notification settings from storage.
//
// It replaces the settings held in memory, so settings another process
// created, changed or deleted (an API process, node.role api) take effect
// here; the retry processor calls it every settingsReload.
func (s *NotificationService) loadSettings(ctx context.Context) error {
	settings, err := s.storage.ListSettings(ctx, &SettingsFilter{Limit: maxLoadedSettings})
	if err != nil {
		return err
	}
	loaded := make(map[string]*NotificationSetting, len(settings))
	for _, setting := range settings {
		loaded[setting.ID] = setting
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(loaded) != len(s.settings) {
		s.logger.Info("loaded notification settings", zap.Int("count", len(loaded)))
	}
	s.settings = loaded
	s.countFast()
	return nil
}

// maxLoadedSettings is the most settings a service holds in memory.
const maxLoadedSettings = 10000

// settingsReload is how often a running service reloads its settings from
// storage, where an API process may have changed them.
var settingsReload = 5 * time.Second

// historyCleanup is how often a running service removes old delivery history.
var historyCleanup = time.Hour

// consumeRetry is the wait before the change stream is consumed again after an
// error.
var consumeRetry = time.Second

// subscribeToEvents subscribes to blockchain events.
func (s *NotificationService) subscribeToEvents() error {
	eventTypes := []events.EventType{
		events.EventTypeBlock,
		events.EventTypeTransaction,
		events.EventTypeLog,
		events.EventTypeReorg,
	}

	subID := events.SubscriptionID("notifications-" + uuid.New().String())
	sub := s.eventBus.Subscribe(subID, eventTypes, nil, s.config.Queue.BufferSize)
	if sub == nil {
		return fmt.Errorf("failed to subscribe to events")
	}

	s.eventSub = sub

	// Process events
	s.wg.Add(1)
	go s.processEvents()

	s.logger.Info("subscribed to blockchain events")
	return nil
}

// processEvents processes blockchain events and creates notifications.
func (s *NotificationService) processEvents() {
	defer s.wg.Done()

	for {
		select {
		case <-s.ctx.Done():
			return
		case event, ok := <-s.eventSub.Channel:
			if !ok {
				return
			}
			s.guard("notifications of an event", func() { s.handleEvent(event) },
				zap.String("type", string(event.Type())))
		}
	}
}

// guard runs one round of a background goroutine and logs a panic in it, so
// that the goroutine goes on with the next one.
func (s *NotificationService) guard(what string, fn func(), fields ...zap.Field) {
	if err := recovered.Call(func() error {
		fn()
		return nil
	}); err != nil {
		s.logger.Error(what+" panicked", append(fields, zap.Error(publicerror.Log(err)), recovered.Stack(err))...)
	}
}

// handleEvent processes an event of the event bus.
func (s *NotificationService) handleEvent(event events.Event) {
	if err := s.notify(s.ctx, event); err != nil {
		s.logger.Error("failed to create notifications", zap.String("type", string(event.Type())), zap.Error(err))
	}
}

// streamTypes are the event types the service notifies of.
var streamTypes = map[events.EventType]bool{
	events.EventTypeBlock:       true,
	events.EventTypeTransaction: true,
	events.EventTypeLog:         true,
	events.EventTypeReorg:       true,
}

// consumeStream consumes the change stream until the service stops,
// starting again after errors.
func (s *NotificationService) consumeStream() {
	defer s.wg.Done()
	for {
		// A panic on a batch is that batch's error, so it is handled again.
		err := s.stream.Consume(s.ctx, s.streamGroup, func(ctx context.Context, batch []port.OutboxEntry) error {
			return recovered.Call(func() error { return s.handleBatch(ctx, batch) })
		})
		if s.ctx.Err() != nil {
			return
		}
		s.logger.Error("change stream consumption stopped; retrying", zap.Error(publicerror.Log(err)), recovered.Stack(err))
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(consumeRetry):
		}
	}
}

// handleBatch creates the notifications of a batch of change stream
// entries, bodyChunk matching events at a time. An error leaves the batch to
// be delivered again; the entries of the chunks delivered by then are
// skipped. After a restart they are not: stored notifications are recognized
// by their ids, and stream settings, which store none, get them again with
// the same ids.
func (s *NotificationService) handleBatch(ctx context.Context, batch []port.OutboxEntry) error {
	var drafts []*draft
	matched := 0 // events the drafts belong to
	for _, entry := range batch {
		if entry.Seq <= s.deliveredSeq || !streamTypes[events.EventType(entry.Type)] {
			continue
		}
		event, err := events.UnmarshalEvent(events.EventType(entry.Type), entry.Data)
		if err != nil {
			s.logger.Error("undecodable change stream entry skipped", zap.Uint64("seq", entry.Seq), zap.Error(err))
			continue
		}
		if sq, ok := event.(events.Sequenced); ok {
			sq.SetSequence(entry.Seq)
		}
		d := s.draft(event)
		if len(d) == 0 {
			continue
		}
		drafts = append(drafts, d...)
		if matched++; matched == bodyChunk {
			if err := s.deliverChunk(ctx, drafts, entry.Seq); err != nil {
				return err
			}
			drafts, matched = nil, 0
		}
	}
	if len(drafts) == 0 {
		return nil
	}
	return s.deliverChunk(ctx, drafts, batch[len(batch)-1].Seq)
}

// deliverChunk delivers the drafts of the change stream up to a sequence.
// What it delivered or counted is not repeated when the batch comes again.
func (s *NotificationService) deliverChunk(ctx context.Context, drafts []*draft, last uint64) error {
	if err := s.deliver(ctx, drafts, s.settled); err != nil {
		return err
	}
	s.deliveredSeq = last
	clear(s.settled)
	return nil
}

// draft is what an event a setting matches has yet to do: the outcome of the
// setting's expressions and the notification to send. A version 2 payload has
// no data until fillBodies.
type draft struct {
	setting    *NotificationSetting
	event      events.Event
	n          *Notification // nil when the expressions notify nothing
	expression expressionOutcome
	// dedupe skips storing a notification whose id exists already (a
	// sequenced event delivered again, or a fast event evaluated again).
	dedupe bool
}

// notify creates, stores and queues the notifications of an event.
func (s *NotificationService) notify(ctx context.Context, event events.Event) error {
	return s.deliver(ctx, s.draft(event), map[string]uint64{})
}

// draft creates the notifications of an event for the durable settings (all
// settings for a reorganization).
func (s *NotificationService) draft(event events.Event) []*draft {
	s.mu.RLock()
	settings := make([]*NotificationSetting, 0, len(s.settings))
	for _, setting := range s.settings {
		if setting.Enabled {
			settings = append(settings, setting)
		}
	}
	s.mu.RUnlock()

	kinds := s.eventKinds(event)
	_, reorg := event.(*events.ReorgEvent)
	var drafts []*draft
	for _, setting := range settings {
		if setting.fast() && !reorg {
			continue // created on the fast path, before the commit
		}
		if d := s.match(setting, event, kinds, ""); d != nil {
			drafts = append(drafts, d)
		}
	}
	return drafts
}

// deliver reads the bodies the drafts still lack, then settles and sends them
// in order. Nothing is counted or sent when a body cannot be read. settled
// keeps what was counted when sending fails, so drafts delivered again count
// once. A setting its expression errors disable gets none of the drafts after
// that.
func (s *NotificationService) deliver(ctx context.Context, drafts []*draft, settled map[string]uint64) error {
	if err := s.fillBodies(ctx, drafts, map[events.Event]json.RawMessage{}); err != nil {
		return err
	}
	disabled := map[string]bool{}
	for _, d := range drafts {
		if disabled[d.setting.ID] {
			continue
		}
		if seq := events.SequenceOf(d.event); seq == 0 || seq > settled[d.setting.ID] {
			settled[d.setting.ID] = seq
			disabled[d.setting.ID] = s.settleExpressions(ctx, d)
		}
		if d.n == nil {
			continue
		}
		if err := s.sendChannels(ctx, d.setting, d.n, d.dedupe); err != nil {
			return err
		}
	}
	return nil
}

// match creates the draft of an event for a setting it matches, nil when it
// does not. The setting's condition runs here, before any body is read. A
// fast event's notification id comes from fastKey.
func (s *NotificationService) match(setting *NotificationSetting, event events.Event, kinds []EventType, fastKey string) *draft {
	kind, ok := s.shouldNotify(setting, event, kinds)
	if !ok {
		return nil
	}
	notification := s.createNotification(setting, event, kind)
	if notification == nil {
		return nil
	}
	d := &draft{
		setting: setting, event: event,
		dedupe: fastKey != "" || events.SequenceOf(event) != 0,
	}
	var notify bool
	if notify, d.expression = s.applyExpressions(setting, event, notification); !notify {
		return d
	}
	if fastKey != "" {
		notification.ID = uuid.NewSHA1(notificationIDSpace, []byte(setting.ID+"/fast/"+fastKey)).String()
	}
	d.n = notification
	return d
}

// shouldNotify checks if a setting should be notified for an event of the
// given kinds (eventKinds) and returns the kind it is notified as: the most
// specific one the setting subscribes to.
func (s *NotificationService) shouldNotify(setting *NotificationSetting, event events.Event, kinds []EventType) (EventType, bool) {
	var eventType EventType
	found := false
	for i := len(kinds) - 1; i >= 0 && !found; i-- {
		for _, et := range setting.EventTypes {
			if et == kinds[i] {
				eventType, found = kinds[i], true
				break
			}
		}
	}
	if !found {
		return "", false
	}

	// Apply filters if present
	if setting.Filter != nil {
		return eventType, s.matchesFilter(setting.Filter, event)
	}

	return eventType, true
}

// convertEventType converts internal event type to notification event type.
func (s *NotificationService) convertEventType(eventType events.EventType) EventType {
	switch eventType {
	case events.EventTypeBlock:
		return EventTypeBlock
	case events.EventTypeTransaction:
		return EventTypeTransaction
	case events.EventTypeLog:
		return EventTypeLog
	case events.EventTypeReorg:
		return EventTypeReorg
	default:
		return EventType(eventType)
	}
}

// matchesFilter checks if an event matches the notification filter.
func (s *NotificationService) matchesFilter(filter *NotifyFilter, event events.Event) bool {
	// If no filter specified, accept all events
	if filter == nil {
		return true
	}

	switch e := event.(type) {
	case *events.TransactionEvent:
		return s.matchesTransactionFilter(filter, e)
	case *events.LogEvent:
		return s.matchesLogFilter(filter, e)
	case *events.BlockEvent:
		// Block events pass through if no specific address filter
		// or if miner address matches
		if len(filter.Addresses) > 0 && e.Block != nil {
			miner := e.Block.Coinbase()
			return containsAddress(filter.Addresses, miner)
		}
		return true
	default:
		return true
	}
}

// matchesTransactionFilter checks if a transaction event matches the filter.
func (s *NotificationService) matchesTransactionFilter(filter *NotifyFilter, e *events.TransactionEvent) bool {
	// Check address filter
	if len(filter.Addresses) > 0 {
		matchedAddress := false
		// Check if From or To address matches any filter address
		if containsAddress(filter.Addresses, e.From) {
			matchedAddress = true
		}
		if e.To != nil && containsAddress(filter.Addresses, *e.To) {
			matchedAddress = true
		}
		if !matchedAddress {
			return false
		}
	}

	// Check minimum value filter
	if filter.MinValue != nil && *filter.MinValue != "" {
		minValue, ok := new(big.Int).SetString(*filter.MinValue, 10)
		if ok {
			txValue, valueOk := new(big.Int).SetString(e.Value, 10)
			if valueOk && txValue.Cmp(minValue) < 0 {
				return false
			}
		}
	}

	return true
}

// matchesLogFilter checks if a log event matches the filter.
func (s *NotificationService) matchesLogFilter(filter *NotifyFilter, e *events.LogEvent) bool {
	if e.Log == nil {
		return false
	}

	// Check address filter (log contract address)
	if len(filter.Addresses) > 0 {
		if !containsAddress(filter.Addresses, e.Log.Address) {
			return false
		}
	}

	// Check topics filter
	if len(filter.Topics) > 0 {
		if !matchesTopics(filter.Topics, e.Log.Topics) {
			return false
		}
	}

	return matchesEvent(filter, e.Log.Topics) && matchesParticipants(filter, e.Log.Topics)
}

// containsAddress checks if an address is in the list.
func containsAddress(addresses []common.Address, addr common.Address) bool {
	for _, a := range addresses {
		if a == addr {
			return true
		}
	}
	return false
}

// matchesTopics checks if log topics match the filter topics.
// Filter topics use the same format as eth_getLogs:
// - Empty array at position matches any topic
// - Non-empty array at position must match one of the values
func matchesTopics(filterTopics [][]common.Hash, logTopics []common.Hash) bool {
	for i, topicOptions := range filterTopics {
		// If we've exhausted log topics, no match
		if i >= len(logTopics) {
			// Unless filter topic is empty (wildcard)
			if len(topicOptions) > 0 {
				return false
			}
			continue
		}

		// Empty array means any topic matches
		if len(topicOptions) == 0 {
			continue
		}

		// Check if log topic matches any of the filter options
		matched := false
		for _, opt := range topicOptions {
			if opt == logTopics[i] {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// createNotification creates a notification from an event.
func (s *NotificationService) createNotification(setting *NotificationSetting, event events.Event, kind EventType) *Notification {
	payload, err := s.createPayload(event, setting.PayloadVersion)
	if err != nil {
		s.logger.Error("failed to create notification payload", zap.Error(err))
		return nil
	}
	payload.EventType = kind
	if le, ok := event.(*events.LogEvent); ok {
		payload.Decoded = decodeFilterEvent(setting.Filter, le.Log)
	}

	id := uuid.New().String()
	if seq := events.SequenceOf(event); seq != 0 {
		// One notification per setting and change stream event.
		id = uuid.NewSHA1(notificationIDSpace, []byte(fmt.Sprintf("%s/%d", setting.ID, seq))).String()
	}
	return &Notification{
		ID:         id,
		SettingID:  setting.ID,
		Type:       setting.Type,
		EventType:  kind,
		Payload:    payload,
		Status:     DeliveryStatusPending,
		RetryCount: 0,
		CreatedAt:  time.Now(),
	}
}

// notificationIDSpace is the UUID namespace of notification ids derived
// from a setting and a change stream sequence.
var notificationIDSpace = uuid.MustParse("6f3c1d52-9a43-4b8e-9d2a-0b7e5c1f4a10")

// createPayload creates an event payload. The data of a version 2 payload is
// left to fillBodies.
func (s *NotificationService) createPayload(event events.Event, version PayloadVersion) (*EventPayload, error) {
	var blockNumber uint64
	var blockHash common.Hash
	chainID := s.chainID.Load()

	// Extract block info based on event type
	switch e := event.(type) {
	case *events.BlockEvent:
		blockNumber = e.Number
		blockHash = e.Hash
	case *events.TransactionEvent:
		blockNumber = e.BlockNumber
		blockHash = e.BlockHash
	case *events.LogEvent:
		if e.Log != nil {
			blockNumber = e.Log.BlockNumber
			blockHash = e.Log.BlockHash
		}
	case *events.ReorgEvent:
		// The newest block both branches share.
		blockNumber = e.ForkNumber
		blockHash = e.ForkHash
	}

	payload := &EventPayload{
		ChainID:     chainID,
		BlockNumber: blockNumber,
		BlockHash:   blockHash,
		Timestamp:   event.Timestamp(),
		EventType:   s.convertEventType(event.Type()),
	}
	if version == PayloadV2 {
		payload.PayloadVersion = PayloadV2
		return payload, nil
	}
	data, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	payload.Data = data
	return payload, nil
}

// enqueueNotification queues a stored notification for delivery unless it
// is queued or being delivered already. When the queue is full it stays
// stored as pending and the retry processor queues it later.
func (s *NotificationService) enqueueNotification(notification *Notification) {
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	if s.inflight[notification.ID] {
		return
	}
	select {
	case s.queue <- notification:
		s.inflight[notification.ID] = true
	default:
		s.logger.Debug("notification queue full, delivery deferred",
			zap.String("notification_id", notification.ID))
	}
}

// delivered ends a notification's queued or delivering state.
func (s *NotificationService) delivered(id string) {
	s.inflightMu.Lock()
	delete(s.inflight, id)
	s.inflightMu.Unlock()
}

// worker processes notifications from the queue.
func (s *NotificationService) worker(id int) {
	defer s.wg.Done()
	s.logger.Debug("notification worker started", zap.Int("worker_id", id))

	for {
		select {
		case <-s.ctx.Done():
			s.logger.Debug("notification worker stopping", zap.Int("worker_id", id))
			return
		case notification, ok := <-s.queue:
			if !ok {
				return
			}
			s.processNotification(notification)
			s.delivered(notification.ID)
		}
	}
}

// processNotification delivers a single notification.
func (s *NotificationService) processNotification(notification *Notification) {
	// The queued copy may be stale (the retry processor read it before an
	// earlier delivery finished): deliver what the storage holds, and
	// nothing that was sent, given up or cancelled already.
	if current, err := s.storage.GetNotification(s.workCtx, notification.ID); err == nil && current != nil {
		switch current.Status {
		case DeliveryStatusSent, DeliveryStatusFailed, DeliveryStatusCancelled:
			return
		}
		notification = current
	}
	s.mu.RLock()
	setting := s.settings[notification.SettingID]
	s.mu.RUnlock()

	if setting == nil {
		s.logger.Warn("notification setting not found",
			zap.String("notification_id", notification.ID),
			zap.String("setting_id", notification.SettingID))
		s.giveUp(notification, "notification setting not found")
		return
	}

	handler, ok := s.handlers[notification.Type]
	if !ok {
		s.logger.Error("no handler for notification type",
			zap.String("type", string(notification.Type)))
		s.giveUp(notification, "no handler for notification type "+string(notification.Type))
		return
	}

	if wait := s.limits.wait(destinationKey(notification.Type, setting.Destination), time.Now()); wait > 0 {
		s.deferDelivery(notification, wait)
		return
	}

	// Update status to sending
	notification.Status = DeliveryStatusRetrying
	if !s.unlessCancelled(notification.ID, func() {
		if err := s.storage.UpdateNotificationStatus(s.workCtx, notification.ID, DeliveryStatusRetrying, ""); err != nil {
			s.logger.Warn("failed to update notification status to retrying",
				zap.String("notification_id", notification.ID),
				zap.Error(err))
		}
	}) {
		return
	}

	// Deliver notification
	start := time.Now()
	result, err := s.attemptDelivery(handler, notification, setting)
	metricDeliverySeconds.WithLabelValues(string(notification.Type)).Observe(time.Since(start).Seconds())
	duration := time.Since(start).Milliseconds()

	// Record history
	history := &DeliveryHistory{
		NotificationID: notification.ID,
		SettingID:      setting.ID,
		Attempt:        notification.RetryCount + 1,
		Result:         result,
		Timestamp:      time.Now(),
	}
	if err := s.storage.SaveDeliveryHistory(s.workCtx, history); err != nil {
		s.logger.Warn("failed to save delivery history",
			zap.String("notification_id", notification.ID),
			zap.Error(err))
	}

	if err != nil || (result != nil && !result.Success) {
		s.handleDeliveryFailure(notification, result, err)
	} else {
		s.handleDeliverySuccess(notification, result, duration)
	}
}

// msgDeliveryPanicked is the error of an attempt that panicked. The setting's
// owner reads it, so it does not carry the panic value.
const msgDeliveryPanicked = publicerror.Internal

// attemptDelivery runs the handler. A panic there is a failed attempt, so the
// notification is retried within the limits and then given up.
func (s *NotificationService) attemptDelivery(handler Handler, notification *Notification, setting *NotificationSetting) (result *DeliveryResult, err error) {
	err = recovered.Call(func() (err error) {
		result, err = handler.Deliver(s.workCtx, notification, setting)
		return err
	})
	var panicked *recovered.PanicError
	if errors.As(err, &panicked) {
		s.logger.Error("notification delivery panicked",
			zap.String("notification_id", notification.ID),
			zap.Error(publicerror.Log(err)), recovered.Stack(err))
		return &DeliveryResult{Error: msgDeliveryPanicked}, nil
	}
	return result, err
}

// unlessCancelled runs write, a change of a notification's delivery state,
// unless the stored notification is cancelled, and reports whether it ran.
// CancelNotification of this process waits for write; a cancel by another
// process (node.role api) can still land between the read and the write.
func (s *NotificationService) unlessCancelled(id string, write func()) bool {
	s.cancelMu.RLock()
	defer s.cancelMu.RUnlock()
	current, err := s.storage.GetNotification(s.workCtx, id)
	if err == nil && current != nil && current.Status == DeliveryStatusCancelled {
		return false
	}
	write()
	return true
}

// giveUp marks a notification that cannot be delivered as failed, so it
// is not retried.
func (s *NotificationService) giveUp(notification *Notification, reason string) {
	s.unlessCancelled(notification.ID, func() {
		if err := s.storage.UpdateNotificationStatus(s.workCtx, notification.ID, DeliveryStatusFailed, reason); err != nil {
			s.logger.Warn("failed to update notification status to failed",
				zap.String("notification_id", notification.ID),
				zap.Error(err))
		}
	})
}

// handleDeliverySuccess handles successful delivery.
func (s *NotificationService) handleDeliverySuccess(notification *Notification, result *DeliveryResult, durationMs int64) {
	now := time.Now()
	notification.Status = DeliveryStatusSent
	notification.SentAt = &now
	metricDeliveries.WithLabelValues(string(notification.Type), "sent").Inc()

	// Sent is recorded over a cancel that came during the delivery. The lock
	// only keeps the two writes from interleaving.
	s.cancelMu.RLock()
	err := s.storage.UpdateNotificationStatus(s.workCtx, notification.ID, DeliveryStatusSent, "")
	s.cancelMu.RUnlock()
	if err != nil {
		s.logger.Warn("failed to update notification status to sent",
			zap.String("notification_id", notification.ID),
			zap.Error(err))
	}
	if err := s.storage.IncrementStats(s.workCtx, notification.SettingID, true, durationMs); err != nil {
		s.logger.Warn("failed to increment notification stats",
			zap.String("setting_id", notification.SettingID),
			zap.Error(err))
	}

	s.logger.Debug("notification delivered",
		zap.String("notification_id", notification.ID),
		zap.Int64("duration_ms", durationMs))
}

// handleDeliveryFailure handles failed delivery.
func (s *NotificationService) handleDeliveryFailure(notification *Notification, result *DeliveryResult, err error) {
	notification.RetryCount++

	errMsg, cause := "", ""
	if err != nil {
		errMsg, cause = publicerror.Text(err), publicerror.Log(err).Error()
		s.logger.Debug("notification delivery error",
			zap.String("notification_id", notification.ID), zap.String("error", cause))
	} else if result != nil {
		errMsg, cause = result.Error, result.Error
	}
	notification.Error = errMsg

	if notification.RetryCount >= s.config.Retry.MaxAttempts {
		notification.Status = DeliveryStatusFailed
		notification.NextRetry = nil
		if !s.unlessCancelled(notification.ID, func() {
			if stErr := s.storage.UpdateNotification(s.workCtx, notification); stErr != nil {
				s.logger.Warn("failed to update notification status to failed",
					zap.String("notification_id", notification.ID),
					zap.Error(stErr))
			}
		}) {
			metricDeliveries.WithLabelValues(string(notification.Type), "cancelled").Inc()
			return
		}
		metricDeliveries.WithLabelValues(string(notification.Type), "failed").Inc()
		if stErr := s.storage.IncrementStats(s.workCtx, notification.SettingID, false, 0); stErr != nil {
			s.logger.Warn("failed to increment failure stats",
				zap.String("setting_id", notification.SettingID),
				zap.Error(stErr))
		}
		s.logger.Warn("notification delivery failed permanently",
			zap.String("notification_id", notification.ID),
			zap.Int("attempts", notification.RetryCount),
			zap.String("error", cause))
	} else {
		// Schedule retry
		delay := s.calculateRetryDelay(notification.RetryCount)
		nextRetry := time.Now().Add(delay)
		notification.NextRetry = &nextRetry
		notification.Status = DeliveryStatusRetrying
		// The retry count and time are stored with the status, so the
		// retry processor waits for them, also after a restart.
		if !s.unlessCancelled(notification.ID, func() {
			if stErr := s.storage.UpdateNotification(s.workCtx, notification); stErr != nil {
				s.logger.Warn("failed to update notification status to retrying",
					zap.String("notification_id", notification.ID),
					zap.Error(stErr))
			}
		}) {
			metricDeliveries.WithLabelValues(string(notification.Type), "cancelled").Inc()
			return
		}
		metricDeliveries.WithLabelValues(string(notification.Type), "retry").Inc()
		s.logger.Debug("scheduling notification retry",
			zap.String("notification_id", notification.ID),
			zap.Int("attempt", notification.RetryCount),
			zap.Duration("delay", delay))
	}
}

// calculateRetryDelay calculates the delay for a retry attempt.
func (s *NotificationService) calculateRetryDelay(attempt int) time.Duration {
	delay := s.config.Retry.InitialDelay
	for i := 1; i < attempt; i++ {
		delay = time.Duration(float64(delay) * s.config.Retry.Multiplier)
	}
	if delay > s.config.Retry.MaxDelay {
		delay = s.config.Retry.MaxDelay
	}
	return delay
}

// retryProcessor periodically checks for notifications to retry.
func (s *NotificationService) retryProcessor() {
	defer s.wg.Done()

	ticker := time.NewTicker(s.config.Queue.FlushInterval)
	defer ticker.Stop()
	reload := time.NewTicker(settingsReload)
	defer reload.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.guard("notification retry round", s.processRetries)
		case <-reload.C:
			s.guard("notification settings reload", s.reloadSettings)
		}
	}
}

// reloadSettings reloads the settings of a running service.
func (s *NotificationService) reloadSettings() {
	if err := s.loadSettings(s.ctx); err != nil && s.ctx.Err() == nil {
		s.logger.Warn("failed to reload notification settings", zap.Error(err))
	}
}

// processRetries processes pending retries.
func (s *NotificationService) processRetries() {
	notifications, err := s.storage.GetPendingNotifications(s.ctx, s.config.Queue.BatchSize)
	if err != nil {
		s.logger.Error("failed to get pending notifications", zap.Error(err))
		return
	}

	// The storage returns the notifications that are due: never attempted
	// (left out of a full queue, or stored before a restart) or due for a
	// retry.
	for _, notification := range notifications {
		s.enqueueNotification(notification)
	}
}

// cleanupProcessor periodically cleans up old history.
func (s *NotificationService) cleanupProcessor() {
	defer s.wg.Done()

	ticker := time.NewTicker(historyCleanup)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.guard("notification history cleanup", s.cleanupHistory)
		}
	}
}

// cleanupHistory removes delivery history past its retention.
func (s *NotificationService) cleanupHistory() {
	if s.config.Storage.HistoryRetention <= 0 {
		return
	}
	before := time.Now().Add(-s.config.Storage.HistoryRetention)
	count, err := s.storage.CleanupOldHistory(s.ctx, before)
	if count > 0 {
		s.logger.Info("cleaned up old notification history", zap.Int64("count", count))
	}
	if err != nil && s.ctx.Err() == nil {
		s.logger.Error("failed to cleanup old history", zap.Error(err))
	}
}

// CreateSetting creates a new notification setting.
func (s *NotificationService) CreateSetting(ctx context.Context, setting *NotificationSetting) (*NotificationSetting, error) {
	if setting.ID == "" {
		setting.ID = uuid.New().String()
	}
	setting.CreatedAt = time.Now()
	setting.UpdatedAt = time.Now()

	if err := s.validateSetting(setting); err != nil {
		return nil, refusedSetting{err}
	}
	if err := s.verifyDestinations(ctx, setting, nil); err != nil {
		return nil, refusedSetting{err}
	}

	if err := s.storage.SaveSetting(ctx, setting); err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.settings[setting.ID] = setting
	s.countFast()
	s.mu.Unlock()

	s.logger.Info("created notification setting",
		zap.String("id", setting.ID),
		zap.String("type", string(setting.Type)))

	return setting, nil
}

// UpdateSetting updates an existing notification setting.
func (s *NotificationService) UpdateSetting(ctx context.Context, setting *NotificationSetting) (*NotificationSetting, error) {
	existing, err := s.storage.GetSetting(ctx, setting.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("setting not found: %s", setting.ID)
	}

	setting.CreatedAt = existing.CreatedAt
	setting.UpdatedAt = time.Now()
	if setting.Owner == "" {
		setting.Owner = existing.Owner // an update does not change the owner
	}

	if err := s.validateSetting(setting); err != nil {
		return nil, refusedSetting{err}
	}
	if err := s.verifyDestinations(ctx, setting, existing); err != nil {
		return nil, refusedSetting{err}
	}

	if err := s.storage.SaveSetting(ctx, setting); err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.settings[setting.ID] = setting
	s.countFast()
	s.mu.Unlock()

	s.logger.Info("updated notification setting",
		zap.String("id", setting.ID))

	return setting, nil
}

// DeleteSetting deletes a notification setting.
func (s *NotificationService) DeleteSetting(ctx context.Context, id string) error {
	if err := s.storage.DeleteSetting(ctx, id); err != nil {
		return err
	}

	s.mu.Lock()
	delete(s.settings, id)
	s.countFast()
	s.mu.Unlock()

	s.logger.Info("deleted notification setting", zap.String("id", id))
	return nil
}

// GetSetting returns a notification setting by ID.
func (s *NotificationService) GetSetting(ctx context.Context, id string) (*NotificationSetting, error) {
	return s.storage.GetSetting(ctx, id)
}

// ListSettings returns notification settings matching the filter.
func (s *NotificationService) ListSettings(ctx context.Context, filter *SettingsFilter) ([]*NotificationSetting, error) {
	return s.storage.ListSettings(ctx, filter)
}

// GetNotification returns a notification by ID.
func (s *NotificationService) GetNotification(ctx context.Context, id string) (*Notification, error) {
	return s.storage.GetNotification(ctx, id)
}

// ListNotifications returns notifications matching the filter.
func (s *NotificationService) ListNotifications(ctx context.Context, filter *NotificationsFilter) ([]*Notification, error) {
	return s.storage.ListNotifications(ctx, filter)
}

// RetryNotification retries a failed notification.
func (s *NotificationService) RetryNotification(ctx context.Context, id string) error {
	notification, err := s.storage.GetNotification(ctx, id)
	if err != nil {
		return err
	}
	if notification == nil {
		return fmt.Errorf("notification not found: %s", id)
	}

	notification.RetryCount = 0
	notification.Status = DeliveryStatusPending
	notification.NextRetry = nil
	notification.Error = ""
	// Stored as pending, the retry processor of the running service (in
	// another process for an API process) delivers it, also when the
	// queue is full.
	if err := s.storage.UpdateNotification(ctx, notification); err != nil {
		return err
	}
	s.mu.RLock()
	running := s.running
	s.mu.RUnlock()
	if running {
		s.enqueueNotification(notification)
	}
	return nil
}

// CancelNotification cancels a pending notification.
func (s *NotificationService) CancelNotification(ctx context.Context, id string) error {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	return s.storage.UpdateNotificationStatus(ctx, id, DeliveryStatusCancelled, "cancelled by user")
}

// GetStats returns statistics for a notification setting.
func (s *NotificationService) GetStats(ctx context.Context, settingID string) (*NotificationStats, error) {
	return s.storage.GetStats(ctx, settingID)
}

// GetDeliveryHistory returns delivery history for a notification.
func (s *NotificationService) GetDeliveryHistory(ctx context.Context, notificationID string) ([]*DeliveryHistory, error) {
	return s.storage.GetDeliveryHistory(ctx, notificationID)
}

// TestSetting tests a notification setting with a sample event.
func (s *NotificationService) TestSetting(ctx context.Context, id string) (*DeliveryResult, error) {
	setting, err := s.storage.GetSetting(ctx, id)
	if err != nil {
		return nil, err
	}
	if setting == nil {
		return nil, fmt.Errorf("setting not found: %s", id)
	}

	// Create a test notification for each channel; the result is the
	// first channel's that failed, or the last one's.
	var result *DeliveryResult
	for _, channel := range setting.channels() {
		handler, ok := s.handlers[channel]
		if !ok {
			return nil, refusedSetting{fmt.Errorf("unsupported notification type: %s", channel)}
		}
		r, err := handler.Deliver(ctx, s.testNotification(setting, channel), setting)
		if err != nil || r == nil || !r.Success {
			// A refused error is logged where it is answered; this one is
			// served, so its cause is logged here.
			if publicerror.Allowed(err) {
				s.logger.Debug("notification test failed", zap.String("setting_id", id), zap.Error(publicerror.Log(err)))
			}
			return r, err
		}
		result = r
	}
	return result, nil
}

// testNotification is the sample notification TestSetting sends.
func (s *NotificationService) testNotification(setting *NotificationSetting, channel NotificationType) *Notification {
	var version PayloadVersion
	if setting.PayloadVersion == PayloadV2 {
		version = PayloadV2
	}
	return &Notification{
		ID:        uuid.New().String(),
		SettingID: setting.ID,
		Type:      channel,
		EventType: EventTypeBlock,
		Payload: &EventPayload{
			ChainID:     1,
			BlockNumber: 12345678,
			BlockHash:   [32]byte{0x01, 0x02, 0x03},
			Timestamp:   time.Now(),
			EventType:   EventTypeBlock,
			Data:        json.RawMessage(`{"test": true, "message": "This is a test notification"}`),

			PayloadVersion: version,
		},
		Status:    DeliveryStatusPending,
		CreatedAt: time.Now(),
	}
}

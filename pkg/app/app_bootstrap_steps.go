package app

// Names of the bootstrap steps newApp runs. Each mode runs some of them,
// in the order bootstrap_steps_test.go pins.
const (
	bootOperations         = "operations"
	bootMode               = "mode"
	bootMultiChain         = "multichain"
	bootRPCArchive         = "rpc_archive"
	bootStorage            = "storage"
	bootEventBus           = "event_bus"
	bootNotifications      = "notifications"
	bootClient             = "client"
	bootNotificationChain  = "notification_chain"
	bootConnection         = "connection"
	bootStorageComplete    = "storage_complete"
	bootFetcher            = "fetcher"
	bootNotificationStream = "notification_stream"
	bootGenesisResolver    = "genesis_resolver"
	bootChangeStream       = "change_stream"
	bootOrderBook          = "order_book"
	bootRecords            = "records"
	bootAttachProgress     = "attach_progress"
	bootAPIServer          = "api_server"
)

// bootstrapTrace is an observation point for tests: when set, it receives
// the name of each bootstrap step as the step starts. It is nil in
// production, where tracing does nothing.
var bootstrapTrace func(step string)

// traceBootstrapStep reports that the bootstrap step name starts.
func traceBootstrapStep(name string) {
	if bootstrapTrace != nil {
		bootstrapTrace(name)
	}
}

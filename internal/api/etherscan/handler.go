package etherscan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	// jobTTL is how long a finished verification stays queryable.
	jobTTL = time.Hour
	// defaultMaxJobs caps the verifications that are pending (queued or running).
	defaultMaxJobs = 256
	// defaultMaxWorkers caps the verifications compiling at the same time.
	// Each one starts a solc process, so the cap stays small.
	defaultMaxWorkers = 2

	// msgTooManyPending is the error returned when the job cap is reached.
	msgTooManyPending = "too many pending verifications, retry later"
	// msgAlreadyVerified is the Etherscan answer for a verified address.
	msgAlreadyVerified = "Contract source code already verified"
	// msgAlreadyPending is the error returned when the address has a pending job.
	msgAlreadyPending = "a verification is already pending for this address"
	// defaultMaxRetainedJobs caps all jobs kept in memory, pending or finished.
	defaultMaxRetainedJobs = 4096

	// msgCancelled is the job message when Close cancels a verification.
	msgCancelled = "Verification cancelled: service shutting down"
	// msgShuttingDown is the error returned after Close.
	msgShuttingDown = "service shutting down"

	// jobStatusPending, jobStatusPass and jobStatusFail are the job states.
	jobStatusPending = "Pending"
	jobStatusPass    = "Pass"
	jobStatusFail    = "Fail"
)

// Handler handles Etherscan-compatible API requests
type Handler struct {
	storage  port.QueryStore
	verifier verifier.Verifier
	logger   *zap.Logger

	// Verification job tracking
	jobs   map[string]*VerificationJob
	jobsMu sync.RWMutex

	// now is the clock used for job expiry; tests replace it.
	now func() time.Time

	// maxJobs is the cap on pending jobs; sem holds one slot per worker.
	maxJobs int
	// maxRetained caps pending and finished jobs together.
	maxRetained int
	sem         chan struct{}

	// ctx is cancelled by Close and bounds every verification; wg tracks them.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed bool // guarded by jobsMu
}

// VerificationJob tracks the status of a verification request
type VerificationJob struct {
	GUID      string
	Address   string
	Status    string // "Pending", "Pass", "Fail"
	Message   string
	CreatedAt time.Time
	// FinishedAt is zero while the job is pending.
	FinishedAt time.Time
}

// Response represents the Etherscan API response format
type Response struct {
	Status  string      `json:"status"`  // "1" for success, "0" for error
	Message string      `json:"message"` // "OK" or error message
	Result  interface{} `json:"result"`
}

// NewHandler creates a new Etherscan API handler. Call Close to stop the
// verifications it started.
func NewHandler(store port.QueryStore, v verifier.Verifier, logger *zap.Logger) *Handler {
	return newHandlerWithLimits(store, v, logger, defaultMaxJobs, defaultMaxWorkers)
}

// newHandlerWithLimits is NewHandler with explicit job and worker limits.
func newHandlerWithLimits(store port.QueryStore, v verifier.Verifier, logger *zap.Logger, maxJobs, maxWorkers int) *Handler {
	ctx, cancel := context.WithCancel(context.Background())
	return &Handler{
		storage:     store,
		verifier:    v,
		logger:      logger,
		jobs:        make(map[string]*VerificationJob),
		now:         time.Now,
		maxJobs:     maxJobs,
		maxRetained: defaultMaxRetainedJobs,
		sem:         make(chan struct{}, maxWorkers),
		ctx:         ctx,
		cancel:      cancel,
	}
}

// Close rejects new verifications, cancels running ones and waits for them.
// It is safe to call more than once.
func (h *Handler) Close() {
	h.jobsMu.Lock()
	h.closed = true
	h.jobsMu.Unlock()
	h.cancel()
	h.wg.Wait()
}

// maxRequestBodyBytes caps a request body (2 MiB, as the JSON-RPC endpoint).
// A larger body is answered with HTTP 413 before it is read to the end. The
// standard library's own form limit is 10 MiB.
const maxRequestBodyBytes = 2 << 20

// ServeHTTP handles incoming requests
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Parse query parameters
	module := r.URL.Query().Get("module")
	action := r.URL.Query().Get("action")

	// Also check form values for POST requests
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		err := r.ParseForm()
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			h.sendError(w, fmt.Sprintf("Request body exceeds the limit of %d bytes", tooLarge.Limit))
			return
		}
		if err == nil {
			if module == "" {
				module = r.FormValue("module")
			}
			if action == "" {
				action = r.FormValue("action")
			}
		}
	}

	h.logger.Debug("etherscan API request",
		zap.String("method", r.Method),
		zap.String("module", module),
		zap.String("action", action))

	// Route to appropriate handler
	switch module {
	case "contract":
		h.handleContract(w, r, action)
	default:
		h.sendError(w, "Invalid module")
	}
}

// handleContract handles contract-related actions
func (h *Handler) handleContract(w http.ResponseWriter, r *http.Request, action string) {
	switch action {
	case "verifysourcecode":
		h.handleVerifySourceCode(w, r)
	case "checkverifystatus":
		h.handleCheckVerifyStatus(w, r)
	case "getabi":
		h.handleGetABI(w, r)
	case "getsourcecode":
		h.handleGetSourceCode(w, r)
	default:
		h.sendError(w, "Invalid action")
	}
}

// handleVerifySourceCode handles source code verification requests
// POST /api?module=contract&action=verifysourcecode
func (h *Handler) handleVerifySourceCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.sendError(w, "POST method required")
		return
	}

	// Parse form data
	if err := r.ParseForm(); err != nil {
		h.sendError(w, "Failed to parse form data")
		return
	}

	// Extract parameters (Etherscan API compatible)
	addressStr := r.FormValue("contractaddress")
	sourceCode := r.FormValue("sourceCode")
	contractName := r.FormValue("contractname")
	compilerVersion := compiler.NormalizeVersion(r.FormValue("compilerversion"))
	optimizationUsed := r.FormValue("optimizationUsed") == "1"
	evmVersion := compiler.NormalizeEVMVersion(r.FormValue("evmversion"))
	constructorArgs := r.FormValue("constructorArguments")
	licenseType := r.FormValue("licenseType")

	// Parse optimization runs (default 200)
	optimizationRuns := 200
	if runs := r.FormValue("runs"); runs != "" {
		if _, err := fmt.Sscanf(runs, "%d", &optimizationRuns); err != nil {
			h.logger.Warn("failed to parse optimization runs, using default",
				zap.String("runs", runs),
				zap.Error(err))
		}
	}

	// Validate required fields
	if addressStr == "" {
		h.sendError(w, "Missing contract address")
		return
	}
	if sourceCode == "" {
		h.sendError(w, "Missing source code")
		return
	}
	if compilerVersion == "" {
		h.sendError(w, "Missing compiler version")
		return
	}

	// Validate address format
	if !common.IsHexAddress(addressStr) {
		h.sendError(w, "Invalid contract address format")
		return
	}

	address := common.HexToAddress(addressStr)

	// A verified contract is never verified again: the source of record
	// cannot be replaced through this public endpoint.
	if verified, err := h.storage.IsContractVerified(r.Context(), address); err != nil {
		h.logger.Error("failed to check contract verification",
			zap.String("address", address.Hex()),
			zap.Error(err))
		h.sendError(w, "Failed to check contract verification")
		return
	} else if verified {
		h.sendError(w, msgAlreadyVerified)
		return
	}

	// Generate GUID for tracking
	guid := uuid.New().String()

	job, admitErr := h.admitJob(guid, address)
	switch {
	case errors.Is(admitErr, errAlreadyPending):
		w.WriteHeader(http.StatusConflict)
		h.sendError(w, msgAlreadyPending)
		return
	case errors.Is(admitErr, errTooManyPending):
		w.WriteHeader(http.StatusTooManyRequests)
		h.sendError(w, msgTooManyPending)
		return
	case errors.Is(admitErr, errHandlerClosed):
		w.WriteHeader(http.StatusServiceUnavailable)
		h.sendError(w, msgShuttingDown)
		return
	}

	// Start verification in background; a worker slot bounds how many compile at once.
	// admitJob already registered it with h.wg.
	go func() {
		defer h.wg.Done()
		if h.ctx.Err() != nil {
			h.updateJobStatus(job, jobStatusFail, msgCancelled)
			return
		}
		select {
		case h.sem <- struct{}{}:
			defer func() { <-h.sem }()
		case <-h.ctx.Done():
			h.updateJobStatus(job, jobStatusFail, msgCancelled)
			return
		}
		h.processVerification(job, address, sourceCode, contractName, compilerVersion, evmVersion, optimizationUsed, optimizationRuns, constructorArgs, licenseType)
	}()

	// Return GUID immediately (Etherscan behavior)
	h.sendSuccess(w, guid)
}

// jobExpired reports whether a finished job is older than jobTTL. A job
// without a finish time never expires.
func jobExpired(j *VerificationJob, now time.Time) bool {
	return !j.FinishedAt.IsZero() && now.Sub(j.FinishedAt) > jobTTL
}

var (
	errTooManyPending = errors.New("too many pending verifications")
	errAlreadyPending = errors.New("verification already pending for address")
	errHandlerClosed  = errors.New("handler closed")
)

// admitJob registers a pending job unless the handler is closed, the address
// already has a pending job, or the job caps are reached. It also counts the
// job in h.wg while holding jobsMu, so Close never waits before the Add of a
// job it let in. Expired finished jobs are dropped on the way; when the
// retained cap is reached the oldest finished jobs go first.
func (h *Handler) admitJob(guid string, address common.Address) (*VerificationJob, error) {
	now := h.now()
	addr := address.Hex()

	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()

	if h.closed {
		return nil, errHandlerClosed
	}

	pending := 0
	samePending := false
	for id, j := range h.jobs {
		switch {
		case j.Status == jobStatusPending:
			pending++
			if j.Address == addr {
				samePending = true
			}
		case jobExpired(j, now):
			delete(h.jobs, id)
		}
	}
	if samePending {
		return nil, errAlreadyPending
	}
	if pending >= h.maxJobs {
		return nil, errTooManyPending
	}
	if len(h.jobs) >= h.maxRetained && !h.evictFinishedLocked(len(h.jobs)-h.maxRetained+1) {
		return nil, errTooManyPending
	}

	job := &VerificationJob{
		GUID:      guid,
		Address:   addr,
		Status:    jobStatusPending,
		Message:   "Verification in progress",
		CreatedAt: now,
	}
	h.jobs[guid] = job
	h.wg.Add(1)
	return job, nil
}

// evictFinishedLocked removes the n finished jobs that finished earliest and
// reports whether there were that many. The caller holds jobsMu.
func (h *Handler) evictFinishedLocked(n int) bool {
	// A full map admits one job at a time, so one is almost always enough and
	// a pass over the map replaces sorting it on every submission.
	if n == 1 {
		return h.evictOldestFinishedLocked()
	}
	finished := make([]*VerificationJob, 0, len(h.jobs))
	for _, j := range h.jobs {
		if j.Status != jobStatusPending {
			finished = append(finished, j)
		}
	}
	if len(finished) < n {
		return false
	}
	sort.Slice(finished, func(a, b int) bool { return finished[a].FinishedAt.Before(finished[b].FinishedAt) })
	for _, j := range finished[:n] {
		delete(h.jobs, j.GUID)
	}
	return true
}

// evictOldestFinishedLocked removes the job that finished earliest and reports
// whether there was one. The caller holds jobsMu.
func (h *Handler) evictOldestFinishedLocked() bool {
	var oldest *VerificationJob
	for _, j := range h.jobs {
		if j.Status != jobStatusPending && (oldest == nil || j.FinishedAt.Before(oldest.FinishedAt)) {
			oldest = j
		}
	}
	if oldest == nil {
		return false
	}
	delete(h.jobs, oldest.GUID)
	return true
}

// processVerification performs the actual verification
func (h *Handler) processVerification(
	job *VerificationJob,
	address common.Address,
	sourceCode, contractName, compilerVersion, evmVersion string,
	optimizationUsed bool,
	optimizationRuns int,
	constructorArgs, licenseType string,
) {
	ctx := h.ctx

	// Check if verifier is available
	if h.verifier == nil {
		h.updateJobStatus(job, jobStatusFail, "Verifier not configured")
		return
	}

	// Build verification request
	req := &verifier.VerificationRequest{
		Address:              address,
		SourceCode:           sourceCode,
		CompilerVersion:      compilerVersion,
		ContractName:         contractName,
		OptimizationEnabled:  optimizationUsed,
		OptimizationRuns:     optimizationRuns,
		EVMVersion:           evmVersion,
		ConstructorArguments: constructorArgs,
		LicenseType:          licenseType,
	}

	// Execute verification
	result, err := h.verifier.Verify(ctx, req)
	if err != nil {
		h.logger.Error("verification failed",
			zap.String("address", address.Hex()),
			zap.Error(err))
		h.updateJobStatus(job, jobStatusFail, fmt.Sprintf("Verification failed: %v", err))
		return
	}

	if !result.Success {
		errMsg := "Bytecode mismatch"
		if result.Error != nil {
			errMsg = result.Error.Error()
		}
		h.updateJobStatus(job, jobStatusFail, errMsg)
		return
	}

	// Another request or process may have verified the address while this
	// job compiled; the earlier record stays.
	if verified, err := h.storage.IsContractVerified(ctx, address); err != nil {
		h.logger.Error("failed to re-check contract verification",
			zap.String("address", address.Hex()),
			zap.Error(err))
		h.updateJobStatus(job, jobStatusFail, "Failed to store verification result")
		return
	} else if verified {
		h.updateJobStatus(job, jobStatusFail, msgAlreadyVerified)
		return
	}

	// Store verification result
	verificationWriter := h.storage

	// Extract contract name from "path/to/file.sol:ContractName" format
	storedName := contractName
	if idx := strings.LastIndex(contractName, ":"); idx != -1 {
		storedName = contractName[idx+1:]
	}

	verification := &port.ContractVerification{
		Address:              address,
		IsVerified:           true,
		Name:                 storedName,
		CompilerVersion:      compilerVersion,
		OptimizationEnabled:  optimizationUsed,
		OptimizationRuns:     optimizationRuns,
		SourceCode:           sourceCode,
		ABI:                  result.ABI,
		ConstructorArguments: constructorArgs,
		VerifiedAt:           time.Now(),
		LicenseType:          licenseType,
		MatchGrade:           result.MatchGrade,
		EVMVersion:           result.EVMVersion,
	}

	if err := verificationWriter.SetContractVerification(ctx, verification); err != nil {
		h.logger.Error("failed to store verification",
			zap.String("address", address.Hex()),
			zap.Error(err))
		h.updateJobStatus(job, jobStatusFail, "Failed to store verification result")
		return
	}

	h.logger.Info("contract verified successfully via Etherscan API",
		zap.String("address", address.Hex()),
		zap.String("compiler", compilerVersion))

	h.updateJobStatus(job, jobStatusPass, "Contract source code verified")
}

// handleCheckVerifyStatus handles verification status check requests
// GET /api?module=contract&action=checkverifystatus&guid=xxx
func (h *Handler) handleCheckVerifyStatus(w http.ResponseWriter, r *http.Request) {
	guid := r.URL.Query().Get("guid")
	if guid == "" {
		guid = r.FormValue("guid")
	}

	if guid == "" {
		h.sendError(w, "Missing guid parameter")
		return
	}

	// Copy the fields under the lock: the verification goroutine updates
	// them through updateJobStatus while this handler runs.
	h.jobsMu.RLock()
	job, exists := h.jobs[guid]
	var status, message string
	if exists {
		status, message = job.Status, job.Message
		// A finished job past its TTL is gone, even if no sweep removed it yet.
		if jobExpired(job, h.now()) {
			exists = false
		}
	}
	h.jobsMu.RUnlock()

	if !exists {
		h.sendError(w, "Unknown guid")
		return
	}

	// Return status in Etherscan format
	switch status {
	case jobStatusPending:
		h.sendResponse(w, "0", "Pending in queue", message)
	case jobStatusPass:
		h.sendResponse(w, "1", "Pass - Verified", message)
	default:
		h.sendResponse(w, "0", "Fail - Unable to verify", message)
	}
}

// handleGetABI handles ABI retrieval requests
// GET /api?module=contract&action=getabi&address=xxx
func (h *Handler) handleGetABI(w http.ResponseWriter, r *http.Request) {
	addressStr := r.URL.Query().Get("address")
	if addressStr == "" {
		h.sendError(w, "Missing address parameter")
		return
	}

	if !common.IsHexAddress(addressStr) {
		h.sendError(w, "Invalid address format")
		return
	}

	address := common.HexToAddress(addressStr)

	// Get verification data
	reader := h.storage

	verification, err := reader.GetContractVerification(context.Background(), address)
	if err != nil {
		if err == port.ErrNotFound {
			h.sendError(w, "Contract source code not verified")
			return
		}
		h.sendError(w, "Failed to get contract data")
		return
	}

	if !verification.IsVerified {
		h.sendError(w, "Contract source code not verified")
		return
	}

	h.sendSuccess(w, verification.ABI)
}

// handleGetSourceCode handles source code retrieval requests
// GET /api?module=contract&action=getsourcecode&address=xxx
func (h *Handler) handleGetSourceCode(w http.ResponseWriter, r *http.Request) {
	addressStr := r.URL.Query().Get("address")
	if addressStr == "" {
		h.sendError(w, "Missing address parameter")
		return
	}

	if !common.IsHexAddress(addressStr) {
		h.sendError(w, "Invalid address format")
		return
	}

	address := common.HexToAddress(addressStr)

	// Get verification data
	reader := h.storage

	verification, err := reader.GetContractVerification(context.Background(), address)
	if err != nil {
		if err == port.ErrNotFound {
			h.sendError(w, "Contract source code not verified")
			return
		}
		h.sendError(w, "Failed to get contract data")
		return
	}

	if !verification.IsVerified {
		h.sendError(w, "Contract source code not verified")
		return
	}

	// Return in Etherscan format (array with single result)
	result := []map[string]interface{}{
		{
			"SourceCode":           verification.SourceCode,
			"ABI":                  verification.ABI,
			"ContractName":         verification.Name,
			"CompilerVersion":      verification.CompilerVersion,
			"OptimizationUsed":     boolToString(verification.OptimizationEnabled),
			"Runs":                 fmt.Sprintf("%d", verification.OptimizationRuns),
			"ConstructorArguments": verification.ConstructorArguments,
			"LicenseType":          verification.LicenseType,
		},
	}

	h.sendSuccess(w, result)
}

// updateJobStatus updates the status of a verification job
func (h *Handler) updateJobStatus(job *VerificationJob, status, message string) {
	h.jobsMu.Lock()
	defer h.jobsMu.Unlock()
	job.Status = status
	job.Message = message
	if status != jobStatusPending {
		job.FinishedAt = h.now()
	}
}

// sendSuccess sends a successful response
func (h *Handler) sendSuccess(w http.ResponseWriter, result interface{}) {
	h.sendResponse(w, "1", "OK", result)
}

// sendError sends an error response
func (h *Handler) sendError(w http.ResponseWriter, message string) {
	h.sendResponse(w, "0", "NOTOK", message)
}

// sendResponse sends a response in Etherscan format
func (h *Handler) sendResponse(w http.ResponseWriter, status, message string, result interface{}) {
	response := Response{
		Status:  status,
		Message: message,
		Result:  result,
	}
	_ = json.NewEncoder(w).Encode(response)
}

// boolToString converts bool to "1" or "0"
func boolToString(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

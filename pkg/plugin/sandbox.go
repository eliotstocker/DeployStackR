package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	defaultMaxMemoryMB     = 64
	defaultTimeoutSeconds  = 30
	defaultMaxConcurrency  = 4
	maxABIPayloadBytes     = 8 * 1024 * 1024
	maxHostReqBytes        = 4 * 1024 * 1024
	maxStderrBytes         = 16 * 1024
	discoveryMemoryLimitMB = 16
	discoveryTimeout       = 2 * time.Second
)

type runStateKey struct{}

type runState struct {
	pluginID string
	runID    string
	handler  HostCallHandler
	lastResp []byte
}

// HostCallHandler handles JSON host_call requests from a Wasm guest.
type HostCallHandler interface {
	Handle(ctx context.Context, reqBytes []byte) []byte
}

// CompiledPlugin wraps a compiled wazero runtime/module with resource caps and concurrency control.
type CompiledPlugin struct {
	pluginID string
	runtime  wazero.Runtime
	compiled wazero.CompiledModule
	limits   ResourceLimits
	sem      chan struct{}
	closeMu  sync.Mutex
	closed   bool
}

// CompilePlugin compiles Wasm bytecode into a sandboxed wazero runtime with memory and concurrency limits.
func CompilePlugin(ctx context.Context, pluginID string, wasmBytes []byte, limits ResourceLimits) (*CompiledPlugin, error) {
	if len(wasmBytes) < 8 {
		return nil, fmt.Errorf("invalid wasm module: empty or truncated")
	}

	memMB := limits.MaxMemoryMB
	if memMB <= 0 {
		memMB = defaultMaxMemoryMB
	}
	timeoutSec := limits.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = defaultTimeoutSeconds
	}
	conc := limits.MaxConcurrency
	if conc <= 0 {
		conc = defaultMaxConcurrency
	}
	effLimits := ResourceLimits{
		MaxMemoryMB:    memMB,
		TimeoutSeconds: timeoutSec,
		MaxConcurrency: conc,
	}

	pages := uint32(memMB * 1024 * 1024 / 65536)
	rtCfg := wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(pages)

	rt := wazero.NewRuntimeWithConfig(ctx, rtCfg)

	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("instantiate wasi preview1: %w", err)
	}

	if err := instantiateHostModule(ctx, rt); err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("instantiate host module: %w", err)
	}

	compiled, err := rt.CompileModule(ctx, wasmBytes)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("compile wasm module: %w", err)
	}

	return &CompiledPlugin{
		pluginID: pluginID,
		runtime:  rt,
		compiled: compiled,
		limits:   effLimits,
		sem:      make(chan struct{}, conc),
	}, nil
}

func instantiateHostModule(ctx context.Context, rt wazero.Runtime) error {
	_, err := rt.NewHostModuleBuilder(HostModuleName).
		NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(callCtx context.Context, mod api.Module, stack []uint64) {
			rs, _ := callCtx.Value(runStateKey{}).(*runState)
			if rs == nil || rs.handler == nil {
				stack[0] = 0
				return
			}
			reqPtr := api.DecodeU32(stack[0])
			reqLen := api.DecodeU32(stack[1])
			if reqLen > maxHostReqBytes {
				resp, _ := json.Marshal(HostResponse{
					OK:    false,
					Error: &ABIError{Code: "ERR_TOO_LARGE", Message: "host_call request exceeds maximum size"},
				})
				rs.lastResp = resp
				stack[0] = api.EncodeU32(uint32(len(resp)))
				return
			}
			mem := mod.Memory()
			if mem == nil {
				stack[0] = 0
				return
			}
			reqBytes, ok := mem.Read(reqPtr, reqLen)
			if !ok {
				resp, _ := json.Marshal(HostResponse{
					OK:    false,
					Error: &ABIError{Code: "ERR_BAD_PTR", Message: "invalid guest memory pointer in host_call"},
				})
				rs.lastResp = resp
				stack[0] = api.EncodeU32(uint32(len(resp)))
				return
			}
			resp := rs.handler.Handle(callCtx, reqBytes)
			rs.lastResp = resp
			stack[0] = api.EncodeU32(uint32(len(resp)))
		}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}).
		Export("host_call").
		NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(callCtx context.Context, mod api.Module, stack []uint64) {
			rs, _ := callCtx.Value(runStateKey{}).(*runState)
			if rs == nil || len(rs.lastResp) == 0 {
				stack[0] = 0
				return
			}
			dstPtr := api.DecodeU32(stack[0])
			dstLen := api.DecodeU32(stack[1])
			mem := mod.Memory()
			if mem == nil || int(dstLen) < len(rs.lastResp) {
				stack[0] = 0
				return
			}
			if !mem.Write(dstPtr, rs.lastResp) {
				stack[0] = 0
				return
			}
			written := uint32(len(rs.lastResp))
			rs.lastResp = nil
			stack[0] = api.EncodeU32(written)
		}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}).
		Export("host_read_response").
		Instantiate(ctx)
	return err
}

// DiscoverManifest executes manifest discovery in a zero-capability, tightly bounded sandbox.
func DiscoverManifest(ctx context.Context, wasmBytes []byte) (*Manifest, error) {
	discCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	cp, err := CompilePlugin(discCtx, "_discover", wasmBytes, ResourceLimits{
		MaxMemoryMB:    discoveryMemoryLimitMB,
		TimeoutSeconds: 2,
		MaxConcurrency: 1,
	})
	if err != nil {
		return nil, err
	}
	defer cp.Close(context.Background())

	resp, err := cp.Call(discCtx, "discover", GuestOpManifest, nil, noopHostHandler{})
	if err != nil {
		return nil, fmt.Errorf("manifest discovery call failed: %w", err)
	}
	if !resp.OK {
		msg := "unknown error"
		if resp.Error != nil {
			msg = resp.Error.Code + ": " + resp.Error.Message
		}
		return nil, fmt.Errorf("manifest discovery returned error: %s", msg)
	}

	var m Manifest
	if err := json.Unmarshal(resp.Result, &m); err != nil {
		return nil, fmt.Errorf("decode manifest json: %w", err)
	}
	return &m, nil
}

type noopHostHandler struct{}

func (noopHostHandler) Handle(_ context.Context, _ []byte) []byte {
	b, _ := json.Marshal(HostResponse{
		OK:    false,
		Error: &ABIError{Code: "ERR_DENIED", Message: "host calls are disabled during manifest discovery"},
	})
	return b
}

// Call instantiates an isolated module instance, invokes ds_call with JSON payload, and tears it down.
func (cp *CompiledPlugin) Call(ctx context.Context, runID, op string, params any, handler HostCallHandler) (res *GuestResponse, callErr error) {
	if cp == nil {
		return nil, fmt.Errorf("compiled plugin is nil")
	}

	cp.closeMu.Lock()
	closed := cp.closed
	cp.closeMu.Unlock()
	if closed {
		return nil, fmt.Errorf("plugin %q is closed", cp.pluginID)
	}

	//acquire concurrency slot respecting caller cancellation
	select {
	case cp.sem <- struct{}{}:
		defer func() { <-cp.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	timeout := time.Duration(cp.limits.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultTimeoutSeconds * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	defer func() {
		if r := recover(); r != nil {
			callErr = fmt.Errorf("plugin %q panicked: %v\n%s", cp.pluginID, r, string(debug.Stack()))
		}
	}()

	var rawParams json.RawMessage
	if params != nil {
		if existing, ok := params.(json.RawMessage); ok {
			rawParams = existing
		} else {
			b, err := json.Marshal(params)
			if err != nil {
				return nil, fmt.Errorf("marshal guest params: %w", err)
			}
			rawParams = b
		}
	}

	reqBytes, err := json.Marshal(GuestRequest{
		Op:     op,
		Params: rawParams,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal guest request: %w", err)
	}
	if len(reqBytes) > maxABIPayloadBytes {
		return nil, fmt.Errorf("guest request exceeds %d bytes", maxABIPayloadBytes)
	}

	rs := &runState{
		pluginID: cp.pluginID,
		runID:    runID,
		handler:  handler,
	}
	runCtx = context.WithValue(runCtx, runStateKey{}, rs)

	var stderrBuf limitedBuffer
	stderrBuf.limit = maxStderrBytes

	modCfg := wazero.NewModuleConfig().
		WithName("").
		WithStderr(&stderrBuf).
		WithStartFunctions()

	mod, err := cp.runtime.InstantiateModule(runCtx, cp.compiled, modCfg)
	if err != nil {
		return nil, wrapWasmErr(cp.pluginID, err, stderrBuf.String())
	}
	defer mod.Close(context.Background())

	//run optional reactor/command initializer if exported
	if initFn := mod.ExportedFunction("_initialize"); initFn != nil {
		if _, err := initFn.Call(runCtx); err != nil {
			return nil, wrapWasmErr(cp.pluginID, err, stderrBuf.String())
		}
	} else if startFn := mod.ExportedFunction("_start"); startFn != nil {
		if _, err := startFn.Call(runCtx); err != nil {
			var exitErr *sys.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 0 {
				return nil, wrapWasmErr(cp.pluginID, err, stderrBuf.String())
			}
		}
		if mod.IsClosed() {
			return nil, fmt.Errorf("plugin %q exited during _start before ds_call", cp.pluginID)
		}
	}

	allocFn := mod.ExportedFunction("ds_alloc")
	callFn := mod.ExportedFunction("ds_call")
	deallocFn := mod.ExportedFunction("ds_dealloc")
	if allocFn == nil || callFn == nil {
		return nil, fmt.Errorf("plugin %q missing required exports ds_alloc/ds_call", cp.pluginID)
	}

	allocRes, err := allocFn.Call(runCtx, uint64(len(reqBytes)))
	if err != nil {
		return nil, wrapWasmErr(cp.pluginID, err, stderrBuf.String())
	}
	reqPtr := api.DecodeU32(allocRes[0])
	if reqPtr == 0 && len(reqBytes) > 0 {
		return nil, fmt.Errorf("plugin %q ds_alloc returned null pointer", cp.pluginID)
	}
	if deallocFn != nil && reqPtr != 0 {
		defer func() {
			_, _ = deallocFn.Call(context.Background(), uint64(reqPtr), uint64(len(reqBytes)))
		}()
	}

	mem := mod.Memory()
	if mem == nil {
		return nil, fmt.Errorf("plugin %q exports no linear memory", cp.pluginID)
	}
	if !mem.Write(reqPtr, reqBytes) {
		return nil, fmt.Errorf("plugin %q guest memory write out of bounds", cp.pluginID)
	}

	callRes, err := callFn.Call(runCtx, uint64(reqPtr), uint64(len(reqBytes)))
	if err != nil {
		return nil, wrapWasmErr(cp.pluginID, err, stderrBuf.String())
	}
	if len(callRes) < 1 {
		return nil, fmt.Errorf("plugin %q ds_call returned no value", cp.pluginID)
	}

	respPtr, respLen := unpackPtrLen(callRes[0])
	if respLen > maxABIPayloadBytes {
		return nil, fmt.Errorf("plugin %q response size %d exceeds max %d", cp.pluginID, respLen, maxABIPayloadBytes)
	}
	if deallocFn != nil && respPtr != 0 {
		defer func() {
			_, _ = deallocFn.Call(context.Background(), uint64(respPtr), uint64(respLen))
		}()
	}

	respBytes, ok := mem.Read(respPtr, respLen)
	if !ok {
		return nil, fmt.Errorf("plugin %q ds_call returned out-of-bounds memory slice", cp.pluginID)
	}

	var parsed GuestResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("plugin %q returned invalid JSON response: %w", cp.pluginID, err)
	}
	return &parsed, nil
}

// Close releases the compiled module and runtime.
func (cp *CompiledPlugin) Close(ctx context.Context) error {
	if cp == nil {
		return nil
	}
	cp.closeMu.Lock()
	if cp.closed {
		cp.closeMu.Unlock()
		return nil
	}
	cp.closed = true
	cp.closeMu.Unlock()

	if cp.compiled != nil {
		_ = cp.compiled.Close(ctx)
	}
	if cp.runtime != nil {
		return cp.runtime.Close(ctx)
	}
	return nil
}

func wrapWasmErr(pluginID string, err error, stderr string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("plugin %q timed out: %w", pluginID, err)
	}
	if stderr != "" {
		return fmt.Errorf("plugin %q wasm execution error: %w (stderr: %s)", pluginID, err, stderr)
	}
	return fmt.Errorf("plugin %q wasm execution error: %w", pluginID, err)
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}

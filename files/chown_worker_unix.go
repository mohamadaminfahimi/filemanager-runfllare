//go:build unix

package files

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

func readPlatformAccounts() []platformAccount {
	var out []platformAccount

	if f, err := os.Open("/etc/passwd"); err == nil {
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, ":")
			if len(fields) < 4 {
				continue
			}
			uid, uerr := strconv.Atoi(fields[2])
			gid, gerr := strconv.Atoi(fields[3])
			if uerr != nil || gerr != nil || uid < 0 || gid < 0 {
				continue
			}
			out = append(out, platformAccount{
				name: fields[0],
				id:   uid,
				gid:  gid,
			})
		}
		_ = f.Close()
	}

	if f, err := os.Open("/etc/group"); err == nil {
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, ":")
			if len(fields) < 3 {
				continue
			}
			gid, gerr := strconv.Atoi(fields[2])
			if gerr != nil || gid < 0 {
				continue
			}
			out = append(out, platformAccount{
				name:    fields[0],
				id:      gid,
				isGroup: true,
			})
		}
		_ = f.Close()
	}

	return out
}

// DirectChownExecutor executes validated ownership changes in-process via lchown.
type DirectChownExecutor struct {
	allowlist *ChownAllowlist
}

// NewDirectChownExecutor builds an in-process ChownExecutor gated by allowlist.
func NewDirectChownExecutor(allowlist *ChownAllowlist) *DirectChownExecutor {
	return &DirectChownExecutor{allowlist: allowlist}
}

func (e *DirectChownExecutor) Allowlist() *ChownAllowlist {
	return e.allowlist
}

func (e *DirectChownExecutor) Close() error {
	return nil
}

func (e *DirectChownExecutor) Capabilities() ChownCapabilityInfo {
	uid := os.Geteuid()
	gid := os.Getegid()
	capChown := DetectProcessCapChown()
	mode := "unprivileged"
	reason := fmt.Sprintf("Process runs as uid=%d gid=%d without CAP_CHOWN; cross-user ownership changes are disallowed by the kernel.", uid, gid)
	if capChown {
		mode = "direct"
		reason = ""
	}
	return ChownCapabilityInfo{
		CanChown:      capChown,
		Mode:          mode,
		ProcessUID:    uid,
		ProcessGID:    gid,
		CapChown:      capChown,
		AllowedOwners: e.allowlist.Labels(),
		Reason:        reason,
	}
}

func (e *DirectChownExecutor) Chown(scopeRoot, relPath string, uid, gid int) error {
	if err := e.allowlist.Allows(uid, gid); err != nil {
		return err
	}
	target, err := ResolveConfinedTarget(scopeRoot, relPath)
	if err != nil {
		return err
	}
	if IsChownUnsupported(target) {
		return ErrChownUnsupported
	}
	if err := syscall.Lchown(target, uid, gid); err != nil {
		kind, classified := ClassifyChownError(err)
		if kind == ChownErrUnsupported {
			MarkChownUnsupported(target)
		}
		return classified
	}
	return nil
}

type workerHandshake struct {
	Ready    bool   `json:"ready"`
	UID      int    `json:"uid"`
	GID      int    `json:"gid"`
	CapChown bool   `json:"capChown"`
	Error    string `json:"error,omitempty"`
}

type chownRPCRequest struct {
	ScopeRoot string `json:"scopeRoot"`
	RelPath   string `json:"relPath"`
	UID       int    `json:"uid"`
	GID       int    `json:"gid"`
}

type chownRPCResponse struct {
	OK     bool           `json:"ok"`
	Kind   ChownErrorKind `json:"kind,omitempty"`
	Detail string         `json:"detail,omitempty"`
}

// WorkerChownExecutor delegates scoped, allowlisted chown operations to an
// isolated child worker over an unnamed AF_UNIX socketpair.
type WorkerChownExecutor struct {
	mu         sync.Mutex
	cmd        *exec.Cmd
	conn       *os.File
	scanner    *bufio.Scanner
	enc        *json.Encoder
	allowlist  *ChownAllowlist
	serverRoot string
	workerUID  int
	workerGID  int
	capChown   bool
	closed     bool
}

// StartChownWorker spawns the dedicated internal chown worker process before
// the main server drops privileges.
func StartChownWorker(executablePath, serverRoot, allowOwnersRaw string, allowRoot bool, allowlist *ChownAllowlist, extraOwners ...string) (*WorkerChownExecutor, error) {
	if strings.TrimSpace(executablePath) == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("failed to resolve executable for chown worker: %w", err)
		}
		executablePath = exe
	}

	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to create chown worker socketpair: %w", err)
	}
	syscall.CloseOnExec(fds[0])

	parentFile := os.NewFile(uintptr(fds[0]), "chown-worker-parent")
	childFile := os.NewFile(uintptr(fds[1]), "chown-worker-child")

	args := []string{"internal-chown-worker", "--root", serverRoot}
	if strings.TrimSpace(allowOwnersRaw) != "" {
		args = append(args, "--allowed-owners", allowOwnersRaw)
	} else {
		var cleanExtras []string
		for _, ex := range extraOwners {
			if t := strings.TrimSpace(ex); t != "" {
				cleanExtras = append(cleanExtras, t)
			}
		}
		if len(cleanExtras) > 0 {
			args = append(args, "--extra-owners", strings.Join(cleanExtras, ","))
		}
	}
	if allowRoot {
		args = append(args, "--allow-root")
	}

	cmd := exec.Command(executablePath, args...)
	cmd.ExtraFiles = []*os.File{childFile}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		_ = parentFile.Close()
		_ = childFile.Close()
		return nil, fmt.Errorf("failed to start chown worker: %w", err)
	}
	_ = childFile.Close()

	_ = parentFile.SetReadDeadline(time.Now().Add(5 * time.Second))
	scanner := bufio.NewScanner(parentFile)
	if !scanner.Scan() {
		scanErr := scanner.Err()
		_ = parentFile.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		if scanErr != nil {
			return nil, fmt.Errorf("chown worker handshake failed: %w", scanErr)
		}
		return nil, errors.New("chown worker exited before completing handshake")
	}
	_ = parentFile.SetReadDeadline(time.Time{})

	var hs workerHandshake
	if err := json.Unmarshal(scanner.Bytes(), &hs); err != nil {
		_ = parentFile.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil, fmt.Errorf("invalid chown worker handshake: %w", err)
	}
	if !hs.Ready {
		_ = parentFile.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		if hs.Error != "" {
			return nil, fmt.Errorf("chown worker rejected startup: %s", hs.Error)
		}
		return nil, errors.New("chown worker rejected startup")
	}

	return &WorkerChownExecutor{
		cmd:        cmd,
		conn:       parentFile,
		scanner:    scanner,
		enc:        json.NewEncoder(parentFile),
		allowlist:  allowlist,
		serverRoot: serverRoot,
		workerUID:  hs.UID,
		workerGID:  hs.GID,
		capChown:   hs.CapChown,
	}, nil
}

func (w *WorkerChownExecutor) Allowlist() *ChownAllowlist {
	return w.allowlist
}

func (w *WorkerChownExecutor) Capabilities() ChownCapabilityInfo {
	mode := "worker"
	reason := ""
	if !w.capChown {
		mode = "worker-unprivileged"
		reason = fmt.Sprintf("Ownership worker runs as uid=%d gid=%d without CAP_CHOWN.", w.workerUID, w.workerGID)
	}
	return ChownCapabilityInfo{
		CanChown:      w.capChown,
		Mode:          mode,
		ProcessUID:    os.Geteuid(),
		ProcessGID:    os.Getegid(),
		CapChown:      w.capChown,
		AllowedOwners: w.allowlist.Labels(),
		Reason:        reason,
	}
}

func (w *WorkerChownExecutor) Chown(scopeRoot, relPath string, uid, gid int) error {
	if err := w.allowlist.Allows(uid, gid); err != nil {
		return err
	}
	verifiedScope, err := VerifySubScope(w.serverRoot, scopeRoot)
	if err != nil {
		return err
	}
	target, err := ResolveConfinedTarget(verifiedScope, relPath)
	if err != nil {
		return err
	}
	if IsChownUnsupported(target) {
		return ErrChownUnsupported
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed || w.conn == nil {
		return errors.New("isolated ownership worker is closed")
	}

	req := chownRPCRequest{
		ScopeRoot: verifiedScope,
		RelPath:   relPath,
		UID:       uid,
		GID:       gid,
	}
	if err := w.enc.Encode(req); err != nil {
		return fmt.Errorf("isolated ownership worker unavailable: %w", err)
	}
	if !w.scanner.Scan() {
		if serr := w.scanner.Err(); serr != nil {
			return fmt.Errorf("isolated ownership worker read failed: %w", serr)
		}
		return errors.New("isolated ownership worker terminated unexpectedly")
	}

	var resp chownRPCResponse
	if err := json.Unmarshal(w.scanner.Bytes(), &resp); err != nil {
		return fmt.Errorf("invalid response from ownership worker: %w", err)
	}
	if resp.OK {
		return nil
	}
	errOut := ErrorFromKind(resp.Kind, resp.Detail)
	if errors.Is(errOut, ErrChownUnsupported) {
		MarkChownUnsupported(target)
	}
	return errOut
}

func (w *WorkerChownExecutor) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	var err error
	if w.conn != nil {
		err = w.conn.Close()
		w.conn = nil
	}
	if w.cmd != nil {
		_ = w.cmd.Wait()
	}
	return err
}

// RunChownWorker runs the isolated worker event loop inside the child process
// communicating on socketFD. It never spawns subshells and confines every
// operation inside serverRoot without following symlinks.
func RunChownWorker(socketFD uintptr, serverRoot string, allowlist *ChownAllowlist) error {
	sock := os.NewFile(socketFD, "chown-worker-fd")
	if sock == nil {
		return errors.New("invalid chown worker socket descriptor")
	}
	defer sock.Close()

	enc := json.NewEncoder(sock)
	if _, err := VerifySubScope(serverRoot, serverRoot); err != nil {
		_ = enc.Encode(workerHandshake{Ready: false, Error: "invalid worker server root"})
		return err
	}

	_ = enc.Encode(workerHandshake{
		Ready:    true,
		UID:      os.Geteuid(),
		GID:      os.Getegid(),
		CapChown: DetectProcessCapChown(),
	})

	scanner := bufio.NewScanner(sock)
	// Cap single request payload size to prevent memory abuse over IPC.
	scanner.Buffer(make([]byte, 4096), 64*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req chownRPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(chownRPCResponse{OK: false, Kind: ChownErrInvalid, Detail: "malformed request"})
			continue
		}

		kind, detail := handleWorkerChownRequest(serverRoot, allowlist, req)
		if kind == ChownErrNone {
			_ = enc.Encode(chownRPCResponse{OK: true})
		} else {
			_ = enc.Encode(chownRPCResponse{OK: false, Kind: kind, Detail: detail})
		}
	}

	return scanner.Err()
}

func handleWorkerChownRequest(serverRoot string, allowlist *ChownAllowlist, req chownRPCRequest) (ChownErrorKind, string) {
	if err := allowlist.Allows(req.UID, req.GID); err != nil {
		return ChownErrDisallowed, safeWorkerDetail(err)
	}
	verifiedScope, err := VerifySubScope(serverRoot, req.ScopeRoot)
	if err != nil {
		kind, _ := ClassifyChownError(err)
		return kind, safeWorkerDetail(err)
	}
	target, err := ResolveConfinedTarget(verifiedScope, req.RelPath)
	if err != nil {
		kind, _ := ClassifyChownError(err)
		return kind, safeWorkerDetail(err)
	}
	if IsChownUnsupported(target) {
		return ChownErrUnsupported, ""
	}
	if err := syscall.Lchown(target, req.UID, req.GID); err != nil {
		kind, _ := ClassifyChownError(err)
		if kind == ChownErrUnsupported {
			MarkChownUnsupported(target)
		}
		return kind, ""
	}
	return ChownErrNone, ""
}

func safeWorkerDetail(err error) string {
	switch {
	case errors.Is(err, ErrChownDisallowed):
		return "requested ownership or path is disallowed"
	case errors.Is(err, os.ErrInvalid):
		return "invalid path or identifier"
	default:
		return ""
	}
}

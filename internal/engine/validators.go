package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	defaultValidatorTimeout = 10 * time.Second
	maxValidatorTimeout     = 300 * time.Second
	maxValidatorOutputBytes = 64 * 1024
)

func runLocalValidators(ctx context.Context, specs []ValidatorSpec) ([]ValidatorResult, bool) {
	results := make([]ValidatorResult, 0, len(specs))
	allPassed := true

	for i, spec := range specs {
		name := spec.Name
		if name == "" {
			name = fmt.Sprintf("validator_%d", i+1)
		}
		res := executeValidator(ctx, name, spec)
		if !res.Passed {
			allPassed = false
		}
		results = append(results, res)
	}
	return results, allPassed
}

func executeValidator(ctx context.Context, name string, spec ValidatorSpec) ValidatorResult {
	start := time.Now()
	kind := spec.Kind
	if kind == "" {
		if spec.Command != "" {
			kind = "shell"
		} else if spec.Path != "" {
			if spec.Contains != "" {
				kind = "file_contains"
			} else {
				kind = "file_exists"
			}
		}
	}

	timeout := defaultValidatorTimeout
	if spec.TimeoutSeconds > 0 {
		timeout = time.Duration(spec.TimeoutSeconds) * time.Second
		if timeout > maxValidatorTimeout {
			timeout = maxValidatorTimeout
		}
	}

	res := ValidatorResult{
		Name: name,
		Kind: kind,
	}

	switch kind {
	case "shell", "command":
		if strings.TrimSpace(spec.Command) == "" {
			res.Passed = false
			res.ExitCode = -1
			res.Error = "validator command must not be empty"
			res.DurationMS = time.Since(start).Milliseconds()
			return res
		}
		vctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		var cmd *exec.Cmd
		switch {
		case len(spec.Args) > 0 || kind == "command":
			cmd = exec.CommandContext(vctx, spec.Command, spec.Args...)
		case runtime.GOOS == "windows":
			cmd = exec.CommandContext(vctx, "cmd", "/C", spec.Command)
		default:
			cmd = exec.CommandContext(vctx, "sh", "-c", spec.Command)
		}
		if spec.WorkDir != "" {
			cmd.Dir = spec.WorkDir
		}

		stdout := &limitedBuffer{max: maxValidatorOutputBytes}
		stderr := &limitedBuffer{max: maxValidatorOutputBytes}
		cmd.Stdout = stdout
		cmd.Stderr = stderr

		err := cmd.Run()
		res.Stdout = stdout.String()
		res.Stderr = stderr.String()
		res.DurationMS = time.Since(start).Milliseconds()
		if err == nil {
			res.Passed = true
			res.ExitCode = 0
			return res
		}
		res.Passed = false
		if errors.Is(vctx.Err(), context.DeadlineExceeded) {
			res.ExitCode = -1
			res.Error = fmt.Sprintf("validator timed out after %s", timeout)
			return res
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			res.Error = exitErr.Error()
			return res
		}
		res.ExitCode = -1
		res.Error = err.Error()
		return res

	case "file_exists":
		info, err := os.Stat(spec.Path)
		res.DurationMS = time.Since(start).Milliseconds()
		if err != nil {
			res.Passed = false
			res.ExitCode = 1
			res.Error = err.Error()
			return res
		}
		if info.IsDir() {
			res.Passed = false
			res.ExitCode = 1
			res.Error = fmt.Sprintf("%q is a directory, expected file", spec.Path)
			return res
		}
		res.Passed = true
		res.ExitCode = 0
		return res

	case "file_contains":
		data, err := os.ReadFile(spec.Path)
		res.DurationMS = time.Since(start).Milliseconds()
		if err != nil {
			res.Passed = false
			res.ExitCode = 1
			res.Error = err.Error()
			return res
		}
		if !strings.Contains(string(data), spec.Contains) {
			res.Passed = false
			res.ExitCode = 1
			res.Error = fmt.Sprintf("file %q does not contain expected substring", spec.Path)
			return res
		}
		res.Passed = true
		res.ExitCode = 0
		return res

	default:
		res.Passed = false
		res.ExitCode = -1
		res.Error = fmt.Sprintf("unsupported validator kind %q", kind)
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	remaining := l.max - l.buf.Len()
	if remaining <= 0 {
		return origLen, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
	}
	_, err := l.buf.Write(p)
	if err != nil {
		return 0, err
	}
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

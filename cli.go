package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type cli struct {
	binary string
}

type cliResponse struct {
	Success *bool           `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   struct {
		Code       json.RawMessage `json:"code"`
		Message    string          `json:"message"`
		Suggestion string          `json:"suggestion"`
	} `json:"error"`
}

type cliError struct {
	Operation string
	Code      string
	Message   string
}

func (e *cliError) Error() string {
	return fmt.Sprintf("Apifox %s [%s] %s", e.Operation, e.Code, e.Message)
}

func (c cli) run(ctx context.Context, args ...string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	operation := strings.Join(args[:2], " ")
	cmd := exec.CommandContext(ctx, c.binary, args...)
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, &cliError{operation, "interrupted", ctx.Err().Error()}
	}

	var response cliResponse
	if exitErr := new(exec.ExitError); errors.As(err, &exitErr) {
		if json.Unmarshal(stdout, &response) != nil || response.Success == nil {
			// Some CLI failures emit the JSON envelope on stderr.
			response = cliResponse{}
			_ = json.Unmarshal(exitErr.Stderr, &response)
		}
		if response.Success == nil || *response.Success {
			return nil, &cliError{operation, fmt.Sprintf("exit_%d", exitErr.ExitCode()), "CLI 命令执行失败，检查 Apifox CLI 版本、登录状态和网络"}
		}
	} else if err != nil {
		return nil, &cliError{operation, "exec_failed", err.Error()}
	} else if json.Unmarshal(stdout, &response) != nil || response.Success == nil {
		return nil, &cliError{operation, "invalid_output", "CLI 未返回预期的 JSON"}
	}

	if !*response.Success {
		code := strings.Trim(string(response.Error.Code), "\"")
		if code == "" || code == "null" {
			code = "cli_error"
		}
		message := response.Error.Message
		if message == "" {
			message = "CLI 返回失败"
		}
		if code == "VALIDATION_FAILED" {
			var validation struct {
				Errors []struct {
					Path    string `json:"path"`
					Message string `json:"message"`
				} `json:"errors"`
			}
			if json.Unmarshal([]byte(response.Error.Suggestion), &validation) == nil {
				for _, detail := range validation.Errors {
					message += fmt.Sprintf("\n%s %s", detail.Path, detail.Message)
				}
			}
		}
		return nil, &cliError{operation, code, message}
	}
	return response.Data, nil
}

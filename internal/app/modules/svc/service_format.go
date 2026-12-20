package svc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os/exec"
	"strings"

	"gopkg.in/yaml.v3"
)

func (s *Service) Format(language string) (string, error) {
	content, err := s.readClipboard()
	if err != nil {
		return "", fmt.Errorf("read clipboard: %w", err)
	}
	if content == "" {
		return "", fmt.Errorf("clipboard is empty")
	}

	var result string

	switch language {
	case "json":
		var doc any
		if err := json.Unmarshal([]byte(content), &doc); err != nil {
			return "", fmt.Errorf("invalid JSON: %w", err)
		}
		formatted, e := json.MarshalIndent(doc, "", "  ")
		if e != nil {
			return "", fmt.Errorf("format JSON failed: %w", e)
		}
		result = string(formatted)
	case "yml", "yaml":
		var doc any
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			return "", fmt.Errorf("invalid YAML: %w", err)
		}
		formatted, e := yaml.Marshal(&doc)
		if e != nil {
			return "", fmt.Errorf("format YAML failed: %w", e)
		}
		result = string(formatted)
	case "sql":
		script := `import sqlparse, sys
print(sqlparse.format(sys.stdin.read(), reindent=True, indent=2, keyword_case='lower'))`
		cmd := exec.Command("python3", "-c", script)
		cmd.Stdin = strings.NewReader(content)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if e := cmd.Run(); e != nil {
			return "", fmt.Errorf("format SQL failed: %s", strings.TrimSpace(stderr.String()))
		}
		result = strings.TrimSpace(stdout.String())
	case "go":
		formatted, e := format.Source([]byte(content))
		if e != nil {
			return "", fmt.Errorf("format Go failed: %w", e)
		}
		result = string(formatted)
	default:
		return "", fmt.Errorf("unsupported language: %s", language)
	}

	if _, err := s.pushClipboard(result, fmt.Sprintf("format %s success", language)); err != nil {
		return result, err
	}
	return result, nil
}

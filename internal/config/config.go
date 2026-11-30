// Package config loads optional environment-name JSON settings. Explicit
// environment values take precedence; no credentials are printed.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func Load(path string) error {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var values map[string]string
	if err = json.Unmarshal(b, &values); err != nil {
		return err
	}
	for key, value := range values {
		if !strings.HasPrefix(key, "MVR_") {
			return fmt.Errorf("unsupported configuration key %q", key)
		}
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return nil
}

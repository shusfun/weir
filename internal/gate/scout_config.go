package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"github.com/shusfun/weir/packages/contracts"
)

// storedConfig 扩展持久化配置文件读写以保留不可变 Role，避免直接改 config.go。
type storedConfig struct {
	Center     string `json:"center"`
	GateID     int64  `json:"gate_id"`
	PrivateKey string `json:"private_key"`
	CAFile     string `json:"ca_file,omitempty"`
	Role       string `json:"role,omitempty"`
}

func loadStoredConfig(path string) (storedConfig, error) {
	if _, err := os.Stat(path + ".pairing"); err == nil {
		return storedConfig{}, errors.New("device pairing is incomplete; retry pairing before starting the agent")
	} else if !errors.Is(err, os.ErrNotExist) {
		return storedConfig{}, err
	}
	var c storedConfig
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if err = validCenter(c.Center); err != nil {
		return c, err
	}
	if c.GateID <= 0 || c.PrivateKey == "" {
		return c, errors.New("device configuration incomplete; pair again")
	}
	if !contracts.ValidGateRole(c.Role) {
		return c, fmt.Errorf("invalid gate role %q", c.Role)
	}
	return c, nil
}

func saveStoredConfig(path string, c storedConfig, group string) error {
	if !contracts.ValidGateRole(c.Role) {
		return fmt.Errorf("invalid gate role %q", c.Role)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if os.Geteuid() == 0 && group != "" {
		if g, err := user.LookupGroup(group); err == nil {
			gid, _ := strconv.Atoi(g.Gid)
			if err = os.Chown(tmp, 0, gid); err != nil {
				return err
			}
			if err = os.Chmod(tmp, 0640); err != nil {
				return err
			}
		}
	}
	return os.Rename(tmp, path)
}

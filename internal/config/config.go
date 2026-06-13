package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server    ServerConfig    `yaml:"server"`
	Auth      AuthConfig      `yaml:"auth"`
	WireGuard WireGuardConfig `yaml:"wireguard"`
	Paths     PathsConfig     `yaml:"paths"`
}

type ServerConfig struct {
	Listen string `yaml:"listen"`
}

type AuthConfig struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type WireGuardConfig struct {
	Interface  string   `yaml:"interface"`
	ListenPort int      `yaml:"listen_port"`
	Endpoint   string   `yaml:"endpoint"`
	IPv4Subnet string   `yaml:"ipv4_subnet"`
	IPv6Subnet string   `yaml:"ipv6_subnet"`
	DefaultDNS []string `yaml:"default_dns"`
	ConfigPath string   `yaml:"config_path"`
}

type PathsConfig struct {
	ClientsDir string `yaml:"clients_dir"`
	BackupsDir string `yaml:"backups_dir"`
	SQLitePath string `yaml:"sqlite_path"`
}

func Load(path string) (*Config, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(content, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	cfg.applyDefaults()

	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Server.Listen == "" {
		c.Server.Listen = "127.0.0.1:8090"
	}
	if c.WireGuard.Interface == "" {
		c.WireGuard.Interface = "wg0"
	}
	if c.WireGuard.ListenPort == 0 {
		c.WireGuard.ListenPort = 51820
	}
	if c.WireGuard.ConfigPath == "" {
		c.WireGuard.ConfigPath = filepath.Join("/etc/wireguard", c.WireGuard.Interface+".conf")
	}
	if c.Paths.ClientsDir == "" {
		c.Paths.ClientsDir = "/opt/oksana-vpn/wireguard/clients"
	}
	if c.Paths.BackupsDir == "" {
		c.Paths.BackupsDir = "/opt/oksana-vpn/wireguard/backups"
	}
	if c.Paths.SQLitePath == "" {
		c.Paths.SQLitePath = "/opt/oksana-vpn/wireguard/state.db"
	}
}

func (c *Config) Validate() error {
	var errs []error

	if c.Auth.Username == "" {
		errs = append(errs, errors.New("auth.username is required"))
	}
	if c.Auth.Password == "" {
		errs = append(errs, errors.New("auth.password is required"))
	}
	if c.WireGuard.Endpoint == "" {
		errs = append(errs, errors.New("wireguard.endpoint is required"))
	}
	if c.WireGuard.ListenPort <= 0 || c.WireGuard.ListenPort > 65535 {
		errs = append(errs, errors.New("wireguard.listen_port must be between 1 and 65535"))
	}
	if _, _, err := net.ParseCIDR(c.WireGuard.IPv4Subnet); err != nil {
		errs = append(errs, fmt.Errorf("wireguard.ipv4_subnet is invalid: %w", err))
	}
	if c.WireGuard.IPv6Subnet != "" {
		if _, _, err := net.ParseCIDR(c.WireGuard.IPv6Subnet); err != nil {
			errs = append(errs, fmt.Errorf("wireguard.ipv6_subnet is invalid: %w", err))
		}
	}
	if c.Paths.ClientsDir == "" || c.Paths.BackupsDir == "" || c.Paths.SQLitePath == "" {
		errs = append(errs, errors.New("paths.clients_dir, paths.backups_dir and paths.sqlite_path are required"))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	return nil
}

package installer

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"oksana-vpn-wireguard/internal/config"
	"oksana-vpn-wireguard/internal/storage"
	"oksana-vpn-wireguard/internal/system"
	"oksana-vpn-wireguard/internal/wireguard"
)

type Service struct {
	cfg      *config.Config
	store    *storage.SQLiteRepository
	runner   system.Runner
	detector *system.Detector
	wg       *wireguard.Service
	logger   *slog.Logger
}

func NewService(cfg *config.Config, store *storage.SQLiteRepository, runner system.Runner, detector *system.Detector, wg *wireguard.Service, logger *slog.Logger) *Service {
	return &Service{
		cfg:      cfg,
		store:    store,
		runner:   runner,
		detector: detector,
		wg:       wg,
		logger:   logger,
	}
}

func (s *Service) Install(ctx context.Context) error {
	if err := s.detector.EnsureSupported(); err != nil {
		return err
	}

	if err := s.ensureDirectories(); err != nil {
		return fmt.Errorf("ensure directories: %w", err)
	}

	if err := s.store.Init(ctx); err != nil {
		return fmt.Errorf("init sqlite: %w", err)
	}

	if err := s.installPackages(ctx); err != nil {
		return fmt.Errorf("install packages: %w", err)
	}

	if err := s.wg.EnsureServerConfig(ctx); err != nil {
		return fmt.Errorf("ensure server config: %w", err)
	}

	if err := s.ensureIPForwarding(ctx); err != nil {
		return fmt.Errorf("ensure ip forwarding: %w", err)
	}

	if err := s.ensureNAT(ctx); err != nil {
		return fmt.Errorf("ensure nat: %w", err)
	}

	if err := s.runner.Run(ctx, "systemctl", "enable", "--now", "wg-quick@"+s.cfg.WireGuard.Interface); err != nil {
		return fmt.Errorf("enable wg-quick service: %w", err)
	}

	return nil
}

func (s *Service) ensureDirectories() error {
	dirs := []string{
		filepath.Dir(s.cfg.Paths.SQLitePath),
		s.cfg.Paths.ClientsDir,
		s.cfg.Paths.BackupsDir,
		filepath.Dir(s.cfg.WireGuard.ConfigPath),
	}

	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) installPackages(ctx context.Context) error {
	platform, err := s.detector.Detect()
	if err != nil {
		return err
	}

	switch platform.PackageManager {
	case "apt":
		if err := s.runner.Run(ctx, "apt", "update"); err != nil {
			return err
		}
		return s.runner.Run(ctx, "apt", "install", "-y", "wireguard", "iptables")
	case "dnf":
		return s.runner.Run(ctx, "dnf", "install", "-y", "wireguard-tools", "iptables")
	case "yum":
		return s.runner.Run(ctx, "yum", "install", "-y", "wireguard-tools", "iptables")
	default:
		return fmt.Errorf("unsupported package manager: %s", platform.PackageManager)
	}
}

func (s *Service) ensureIPForwarding(ctx context.Context) error {
	if err := s.writeKernelSetting("/proc/sys/net/ipv4/ip_forward", "1\n"); err != nil {
		return err
	}
	if err := s.writePersistentSysctl("net.ipv4.ip_forward=1"); err != nil {
		return err
	}

	if s.cfg.WireGuard.IPv6Subnet != "" {
		if err := s.writeKernelSetting("/proc/sys/net/ipv6/conf/all/forwarding", "1\n"); err != nil {
			return err
		}
		if err := s.writePersistentSysctl("net.ipv6.conf.all.forwarding=1"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ensureNAT(ctx context.Context) error {
	if err := s.runner.Run(ctx, "iptables", "-t", "nat", "-C", "POSTROUTING", "-s", s.cfg.WireGuard.IPv4Subnet, "-j", "MASQUERADE"); err == nil {
		return s.ensureForwardRules(ctx)
	}

	if err := s.runner.Run(ctx, "iptables", "-t", "nat", "-A", "POSTROUTING", "-s", s.cfg.WireGuard.IPv4Subnet, "-j", "MASQUERADE"); err != nil {
		return err
	}

	return s.ensureForwardRules(ctx)
}

func (s *Service) ensureForwardRules(ctx context.Context) error {
	externalIface, err := s.defaultInterface(ctx)
	if err != nil {
		return err
	}

	if err := s.runner.Run(ctx, "iptables", "-C", "FORWARD", "-i", s.cfg.WireGuard.Interface, "-o", externalIface, "-j", "ACCEPT"); err != nil {
		if err := s.runner.Run(ctx, "iptables", "-I", "FORWARD", "1", "-i", s.cfg.WireGuard.Interface, "-o", externalIface, "-j", "ACCEPT"); err != nil {
			return err
		}
	}

	if err := s.runner.Run(ctx, "iptables", "-C", "FORWARD", "-i", externalIface, "-o", s.cfg.WireGuard.Interface, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
		if err := s.runner.Run(ctx, "iptables", "-I", "FORWARD", "2", "-i", externalIface, "-o", s.cfg.WireGuard.Interface, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) defaultInterface(ctx context.Context) (string, error) {
	output, err := s.runner.Output(ctx, "ip", "route", "show", "default")
	if err != nil {
		return "", err
	}

	fields := strings.Fields(output)
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == "dev" {
			return fields[i+1], nil
		}
	}

	return "", fmt.Errorf("default network interface not found")
}

func (s *Service) writeKernelSetting(path, value string) error {
	return os.WriteFile(path, []byte(value), 0o644)
}

func (s *Service) writePersistentSysctl(setting string) error {
	const sysctlPath = "/etc/sysctl.d/99-oksana-vpn-wireguard.conf"

	var lines []string
	if content, err := os.ReadFile(sysctlPath); err == nil {
		for _, line := range strings.Split(string(content), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, strings.Split(setting, "=")[0]+"=") {
				continue
			}
			lines = append(lines, line)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	lines = append(lines, setting)
	return os.WriteFile(sysctlPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

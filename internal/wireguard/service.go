package wireguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"oksana-vpn-wireguard/internal/config"
	"oksana-vpn-wireguard/internal/storage"
	"oksana-vpn-wireguard/internal/system"
)

var clientNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

type Service struct {
	cfg    *config.Config
	store  *storage.SQLiteRepository
	runner system.Runner
	logger *slog.Logger
	now    func() time.Time
}

func NewService(cfg *config.Config, store *storage.SQLiteRepository, runner system.Runner, logger *slog.Logger) *Service {
	return &Service{
		cfg:    cfg,
		store:  store,
		runner: runner,
		logger: logger,
		now:    time.Now,
	}
}

func (s *Service) EnsureServerConfig(ctx context.Context) error {
	if _, err := os.Stat(s.cfg.WireGuard.ConfigPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := ensureParentDir(s.cfg.WireGuard.ConfigPath); err != nil {
		return err
	}

	privateKey, publicKey, err := s.GenerateKeys(ctx)
	if err != nil {
		return err
	}

	externalIface, err := s.defaultInterface(ctx)
	if err != nil {
		return err
	}

	ipv4Address, err := firstIP(s.cfg.WireGuard.IPv4Subnet)
	if err != nil {
		return err
	}

	addresses := []string{ipv4Address}
	if s.cfg.WireGuard.IPv6Subnet != "" {
		ipv6Address, err := firstIP(s.cfg.WireGuard.IPv6Subnet)
		if err != nil {
			return err
		}
		addresses = append(addresses, ipv6Address)
	}

	content := strings.Join([]string{
		"# Managed by Oksana VPN WireGuard Agent",
		"# ENDPOINT " + s.cfg.WireGuard.Endpoint,
		"# PUBLIC_KEY " + publicKey,
		"[Interface]",
		"Address = " + strings.Join(addresses, ", "),
		fmt.Sprintf("ListenPort = %d", s.cfg.WireGuard.ListenPort),
		"PrivateKey = " + privateKey,
		"SaveConfig = false",
		fmt.Sprintf("PostUp = iptables -t nat -C POSTROUTING -s %s -j MASQUERADE || iptables -t nat -A POSTROUTING -s %s -j MASQUERADE", s.cfg.WireGuard.IPv4Subnet, s.cfg.WireGuard.IPv4Subnet),
		fmt.Sprintf("PostUp = iptables -C FORWARD -i %s -o %%i -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT || iptables -I FORWARD 1 -i %s -o %%i -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT", externalIface, externalIface),
		fmt.Sprintf("PostUp = iptables -C FORWARD -i %%i -o %s -j ACCEPT || iptables -I FORWARD 1 -i %%i -o %s -j ACCEPT", externalIface, externalIface),
		fmt.Sprintf("PostDown = iptables -t nat -C POSTROUTING -s %s -j MASQUERADE && iptables -t nat -D POSTROUTING -s %s -j MASQUERADE || true", s.cfg.WireGuard.IPv4Subnet, s.cfg.WireGuard.IPv4Subnet),
		fmt.Sprintf("PostDown = iptables -C FORWARD -i %s -o %%i -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT && iptables -D FORWARD -i %s -o %%i -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT || true", externalIface, externalIface),
		fmt.Sprintf("PostDown = iptables -C FORWARD -i %%i -o %s -j ACCEPT && iptables -D FORWARD -i %%i -o %s -j ACCEPT || true", externalIface, externalIface),
		"",
	}, "\n")

	return os.WriteFile(s.cfg.WireGuard.ConfigPath, []byte(content), 0o600)
}

func (s *Service) CreateClient(ctx context.Context, name string) (ClientResponse, error) {
	if err := s.ensureReady(ctx); err != nil {
		return ClientResponse{}, err
	}
	if !clientNamePattern.MatchString(name) {
		return ClientResponse{}, &StatusError{Code: http.StatusBadRequest, Message: "invalid client name"}
	}

	exists, err := s.store.Exists(ctx, name)
	if err != nil {
		return ClientResponse{}, err
	}
	if exists {
		return ClientResponse{}, &StatusError{Code: http.StatusConflict, Message: "client already exists"}
	}

	privateKey, publicKey, err := s.GenerateKeys(ctx)
	if err != nil {
		return ClientResponse{}, err
	}

	presharedKey, err := s.runner.Output(ctx, "wg", "genpsk")
	if err != nil {
		return ClientResponse{}, err
	}

	ipv4, ipv6, err := s.AllocateIP(ctx)
	if err != nil {
		return ClientResponse{}, err
	}

	clientConfig, err := s.renderClientConfig(ctx, privateKey, presharedKey, ipv4, ipv6)
	if err != nil {
		return ClientResponse{}, err
	}

	clientPath := filepath.Join(s.cfg.Paths.ClientsDir, name+".conf")
	now := s.now().UTC()
	record := storage.Client{
		Name:         name,
		PrivateKey:   privateKey,
		PublicKey:    publicKey,
		PresharedKey: presharedKey,
		IPv4:         ipv4,
		Enabled:      true,
		ConfigPath:   clientPath,
		Config:       clientConfig,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := os.MkdirAll(s.cfg.Paths.ClientsDir, 0o755); err != nil {
		return ClientResponse{}, err
	}

	if err := s.writeConfigMutation(func(content string) (string, error) {
		return appendPeerBlock(content, buildPeerBlock(name, publicKey, presharedKey, ipv4, ipv6)), nil
	}); err != nil {
		return ClientResponse{}, err
	}

	record, err = s.store.CreateClient(ctx, record)
	if err != nil {
		_ = s.writeConfigMutation(func(content string) (string, error) {
			updated, _ := removePeerBlock(content, name)
			return updated, nil
		})
		return ClientResponse{}, err
	}

	if err := os.WriteFile(clientPath, []byte(clientConfig), 0o600); err != nil {
		_ = s.store.DeleteClient(ctx, name)
		_ = s.writeConfigMutation(func(content string) (string, error) {
			updated, _ := removePeerBlock(content, name)
			return updated, nil
		})
		return ClientResponse{}, err
	}

	if err := s.SyncConfig(ctx); err != nil {
		_ = s.store.DeleteClient(ctx, name)
		_ = os.Remove(clientPath)
		_ = s.writeConfigMutation(func(content string) (string, error) {
			updated, _ := removePeerBlock(content, name)
			return updated, nil
		})
		return ClientResponse{}, err
	}

	return ClientResponse{
		Name:    record.Name,
		Address: record.IPv4,
		Enabled: record.Enabled,
		Config:  clientConfig,
	}, nil
}

func (s *Service) DeleteClient(ctx context.Context, name string) error {
	if err := s.ensureReady(ctx); err != nil {
		return err
	}

	client, err := s.store.GetClientByName(ctx, name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &StatusError{Code: http.StatusNotFound, Message: "client not found"}
		}
		return err
	}

	if err := s.writeConfigMutation(func(content string) (string, error) {
		updated, _ := removePeerBlock(content, name)
		return updated, nil
	}); err != nil {
		return err
	}

	if err := s.SyncConfig(ctx); err != nil {
		return err
	}

	if err := s.store.DeleteClient(ctx, name); err != nil {
		return err
	}

	if err := os.Remove(client.ConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}

func (s *Service) DisableClient(ctx context.Context, name string) (ClientResponse, error) {
	if err := s.ensureReady(ctx); err != nil {
		return ClientResponse{}, err
	}

	client, err := s.store.GetClientByName(ctx, name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ClientResponse{}, &StatusError{Code: http.StatusNotFound, Message: "client not found"}
		}
		return ClientResponse{}, err
	}
	if !client.Enabled {
		return ClientResponse{Name: client.Name, Address: client.IPv4, Enabled: false}, nil
	}

	if err := s.writeConfigMutation(func(content string) (string, error) {
		updated, _ := removePeerBlock(content, name)
		return updated, nil
	}); err != nil {
		return ClientResponse{}, err
	}

	if err := s.SyncConfig(ctx); err != nil {
		return ClientResponse{}, err
	}

	disabledAt := s.now().UTC()
	if err := s.store.UpdateClientState(ctx, name, false, &disabledAt); err != nil {
		return ClientResponse{}, err
	}

	return ClientResponse{Name: client.Name, Address: client.IPv4, Enabled: false}, nil
}

func (s *Service) EnableClient(ctx context.Context, name string) (ClientResponse, error) {
	if err := s.ensureReady(ctx); err != nil {
		return ClientResponse{}, err
	}

	client, err := s.store.GetClientByName(ctx, name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ClientResponse{}, &StatusError{Code: http.StatusNotFound, Message: "client not found"}
		}
		return ClientResponse{}, err
	}
	if client.Enabled {
		clientConfig, _ := os.ReadFile(client.ConfigPath)
		return ClientResponse{Name: client.Name, Address: client.IPv4, Enabled: true, Config: string(clientConfig)}, nil
	}

	ipv6 := ""
	if s.cfg.WireGuard.IPv6Subnet != "" {
		host, err := hostFromClientIPv4(client.IPv4)
		if err != nil {
			return ClientResponse{}, err
		}
		ipv6 = s.allocateIPv6(host)
	}

	if err := s.writeConfigMutation(func(content string) (string, error) {
		if strings.Contains(content, "# BEGIN_PEER "+name) {
			return content, nil
		}
		return appendPeerBlock(content, buildPeerBlock(name, client.PublicKey, client.PresharedKey, client.IPv4, ipv6)), nil
	}); err != nil {
		return ClientResponse{}, err
	}

	if err := s.SyncConfig(ctx); err != nil {
		return ClientResponse{}, err
	}

	if err := s.store.UpdateClientState(ctx, name, true, nil); err != nil {
		return ClientResponse{}, err
	}

	clientConfig, err := os.ReadFile(client.ConfigPath)
	if err != nil {
		return ClientResponse{}, err
	}

	return ClientResponse{Name: client.Name, Address: client.IPv4, Enabled: true, Config: string(clientConfig)}, nil
}

func (s *Service) ListClients(ctx context.Context) ([]ClientResponse, error) {
	if err := s.store.Init(ctx); err != nil {
		return nil, err
	}

	clients, err := s.store.ListClients(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]ClientResponse, 0, len(clients))
	for _, client := range clients {
		result = append(result, ClientResponse{
			Name:    client.Name,
			Address: client.IPv4,
			Enabled: client.Enabled,
		})
	}

	return result, nil
}

func (s *Service) GetClientConfig(ctx context.Context, name string) (string, error) {
	if err := s.ensureReady(ctx); err != nil {
		return "", err
	}

	client, err := s.store.GetClientByName(ctx, name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", &StatusError{Code: http.StatusNotFound, Message: "client not found"}
		}
		return "", err
	}

	content, err := os.ReadFile(client.ConfigPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", &StatusError{Code: http.StatusNotFound, Message: "client config not found"}
		}
		return "", err
	}

	return string(content), nil
}

func (s *Service) GetStatus(ctx context.Context) (Status, error) {
	if err := s.store.Init(ctx); err != nil {
		return Status{}, err
	}

	count, err := s.store.CountClients(ctx)
	if err != nil {
		return Status{}, err
	}

	installed := true
	if _, err := os.Stat(s.cfg.WireGuard.ConfigPath); err != nil {
		installed = false
	}

	running := s.runner.Run(ctx, "wg", "show", s.cfg.WireGuard.Interface) == nil

	return Status{
		Installed: installed,
		Running:   running,
		Interface: s.cfg.WireGuard.Interface,
		Clients:   count,
	}, nil
}

func (s *Service) AllocateIP(ctx context.Context) (string, string, error) {
	allocated, err := s.store.ListAllocatedIPv4(ctx)
	if err != nil {
		return "", "", err
	}

	_, subnet, err := net.ParseCIDR(s.cfg.WireGuard.IPv4Subnet)
	if err != nil {
		return "", "", err
	}

	used := make(map[string]struct{}, len(allocated))
	for _, address := range allocated {
		used[strings.Split(address, "/")[0]] = struct{}{}
	}

	base := subnet.IP.Mask(subnet.Mask).To4()
	if base == nil {
		return "", "", fmt.Errorf("only ipv4 subnets are supported for client allocation")
	}

	for host := 2; host < 255; host++ {
		candidate := net.IPv4(base[0], base[1], base[2], byte(host)).String()
		if _, ok := used[candidate]; ok {
			continue
		}

		ipv4 := candidate + "/32"
		ipv6 := ""
		if s.cfg.WireGuard.IPv6Subnet != "" {
			ipv6 = s.allocateIPv6(host)
		}

		return ipv4, ipv6, nil
	}

	return "", "", &StatusError{Code: http.StatusConflict, Message: "wireguard subnet is full"}
}

func (s *Service) GenerateKeys(ctx context.Context) (privateKey string, publicKey string, err error) {
	privateKey, err = s.runner.Output(ctx, "wg", "genkey")
	if err != nil {
		return "", "", err
	}

	publicKey, err = s.runner.OutputWithInput(ctx, privateKey, "wg", "pubkey")
	if err != nil {
		return "", "", err
	}

	return privateKey, publicKey, nil
}

func (s *Service) SyncConfig(ctx context.Context) error {
	stripped, err := s.runner.Output(ctx, "wg-quick", "strip", s.cfg.WireGuard.Interface)
	if err != nil {
		return err
	}

	tempFile, err := os.CreateTemp("", "wg-sync-*.conf")
	if err != nil {
		return err
	}
	defer os.Remove(tempFile.Name())
	defer tempFile.Close()

	if _, err := tempFile.WriteString(stripped); err != nil {
		return err
	}

	if err := tempFile.Chmod(0o600); err != nil {
		return err
	}

	if err := s.runner.Run(ctx, "wg", "syncconf", s.cfg.WireGuard.Interface, tempFile.Name()); err != nil {
		return err
	}

	return nil
}

func (s *Service) renderClientConfig(ctx context.Context, privateKey, presharedKey, ipv4, ipv6 string) (string, error) {
	serverPublicKey, err := s.serverPublicKey(ctx)
	if err != nil {
		return "", err
	}

	addresses := []string{strings.Replace(ipv4, "/32", "/24", 1)}
	if ipv6 != "" {
		addresses = append(addresses, strings.Replace(ipv6, "/128", "/64", 1))
	}

	allowedIPs := "0.0.0.0/0"
	if ipv6 != "" {
		allowedIPs += ", ::/0"
	}

	lines := []string{
		"[Interface]",
		"PrivateKey = " + privateKey,
		"Address = " + strings.Join(addresses, ", "),
		"DNS = " + strings.Join(s.cfg.WireGuard.DefaultDNS, ", "),
		"",
		"[Peer]",
		"PublicKey = " + serverPublicKey,
		"PresharedKey = " + presharedKey,
		"AllowedIPs = " + allowedIPs,
		fmt.Sprintf("Endpoint = %s:%d", s.cfg.WireGuard.Endpoint, s.cfg.WireGuard.ListenPort),
		"PersistentKeepalive = 25",
		"",
	}

	return strings.Join(lines, "\n"), nil
}

func (s *Service) serverPublicKey(ctx context.Context) (string, error) {
	content, err := os.ReadFile(s.cfg.WireGuard.ConfigPath)
	if err != nil {
		return "", err
	}

	for _, line := range strings.Split(string(content), "\n") {
		if strings.HasPrefix(line, "# PUBLIC_KEY ") {
			return strings.TrimPrefix(line, "# PUBLIC_KEY "), nil
		}
		if strings.HasPrefix(line, "PrivateKey = ") {
			privateKey := strings.TrimPrefix(line, "PrivateKey = ")
			return s.runner.OutputWithInput(ctx, privateKey, "wg", "pubkey")
		}
	}

	return "", fmt.Errorf("server public key not found")
}

func (s *Service) writeConfigMutation(mutate func(string) (string, error)) error {
	if err := backupConfig(s.cfg.WireGuard.ConfigPath, s.cfg.Paths.BackupsDir, s.now()); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	content, err := os.ReadFile(s.cfg.WireGuard.ConfigPath)
	if err != nil {
		return err
	}

	updated, err := mutate(string(content))
	if err != nil {
		return err
	}

	return os.WriteFile(s.cfg.WireGuard.ConfigPath, []byte(updated), 0o600)
}

func (s *Service) allocateIPv6(host int) string {
	base := strings.Split(s.cfg.WireGuard.IPv6Subnet, "/")[0]
	base = strings.TrimSuffix(base, "::")
	return fmt.Sprintf("%s::%d/128", base, host)
}

func hostFromClientIPv4(ipv4 string) (int, error) {
	ip := net.ParseIP(strings.Split(ipv4, "/")[0]).To4()
	if ip == nil {
		return 0, fmt.Errorf("invalid ipv4: %s", ipv4)
	}
	return int(ip[3]), nil
}

func (s *Service) ensureReady(ctx context.Context) error {
	if err := s.store.Init(ctx); err != nil {
		return err
	}
	if _, err := os.Stat(s.cfg.WireGuard.ConfigPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &StatusError{Code: http.StatusPreconditionFailed, Message: "wireguard is not installed"}
		}
		return err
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

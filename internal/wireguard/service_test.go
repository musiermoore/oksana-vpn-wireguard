package wireguard

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"log/slog"

	"oksana-vpn-wireguard/internal/config"
	"oksana-vpn-wireguard/internal/storage"
)

type fakeRunner struct{}

func (f fakeRunner) Run(_ context.Context, _ string, _ ...string) error {
	return nil
}

func (f fakeRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	switch name {
	case "wg":
		if len(args) > 0 && args[0] == "genkey" {
			return "private-key", nil
		}
		if len(args) > 0 && args[0] == "pubkey" {
			return "public-key", nil
		}
		if len(args) > 0 && args[0] == "genpsk" {
			return "psk-key", nil
		}
	case "wg-quick":
		return "[Interface]\nListenPort = 51820\n", nil
	}
	return "", nil
}

func (f fakeRunner) OutputWithInput(_ context.Context, input string, name string, args ...string) (string, error) {
	if name == "wg" && len(args) > 0 && args[0] == "pubkey" && input == "private-key" {
		return "public-key", nil
	}
	return f.Output(context.Background(), name, args...)
}

func TestAllocateIP(t *testing.T) {
	ctx := context.Background()
	tempDir := t.TempDir()
	repo, err := storage.NewSQLiteRepository(filepath.Join(tempDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	if err := repo.Init(ctx); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		WireGuard: config.WireGuardConfig{
			IPv4Subnet: "10.7.0.0/24",
			IPv6Subnet: "fddd:2c4:2c4:2c4::/64",
		},
	}
	service := NewService(cfg, repo, fakeRunner{}, slog.New(slog.NewTextHandler(os.Stdout, nil)))

	ipv4, ipv6, err := service.AllocateIP(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if ipv4 != "10.7.0.2/32" {
		t.Fatalf("unexpected ipv4 allocation: %s", ipv4)
	}
	if ipv6 != "fddd:2c4:2c4:2c4::2/128" {
		t.Fatalf("unexpected ipv6 allocation: %s", ipv6)
	}
}

func TestGetClientConfig(t *testing.T) {
	ctx := context.Background()
	tempDir := t.TempDir()
	repo, err := storage.NewSQLiteRepository(filepath.Join(tempDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	if err := repo.Init(ctx); err != nil {
		t.Fatal(err)
	}

	configPath := filepath.Join(tempDir, "clients", "user_1.conf")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}

	expected := "[Interface]\nPrivateKey = private-key\n"
	if err := os.WriteFile(configPath, []byte(expected), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = repo.CreateClient(ctx, storage.Client{
		Name:         "user_1",
		PrivateKey:   "private-key",
		PublicKey:    "public-key",
		PresharedKey: "psk-key",
		IPv4:         "10.7.0.2/32",
		Enabled:      true,
		ConfigPath:   configPath,
		CreatedAt:    testTime(),
		UpdatedAt:    testTime(),
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		WireGuard: config.WireGuardConfig{
			IPv4Subnet: "10.7.0.0/24",
			ConfigPath: filepath.Join(tempDir, "wg0.conf"),
		},
	}
	if err := os.WriteFile(cfg.WireGuard.ConfigPath, []byte("[Interface]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := NewService(cfg, repo, fakeRunner{}, slog.New(slog.NewTextHandler(os.Stdout, nil)))

	got, err := service.GetClientConfig(ctx, "user_1")
	if err != nil {
		t.Fatal(err)
	}

	if got != expected {
		t.Fatalf("unexpected config:\n%s", got)
	}
}

func testTime() time.Time {
	return time.Date(2026, 6, 13, 12, 0, 0, 0, time.UTC)
}

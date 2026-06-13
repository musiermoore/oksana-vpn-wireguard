package system

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

type Platform struct {
	OS             string
	Version        int
	PackageManager string
	Container      bool
}

type Detector struct{}

func NewDetector() *Detector {
	return &Detector{}
}

func (d *Detector) EnsureSupported() error {
	if os.Geteuid() != 0 {
		return errors.New("agent must run with root privileges")
	}

	platform, err := d.Detect()
	if err != nil {
		return err
	}

	if platform.Container && runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return fmt.Errorf("containerized environment is unsupported on architecture %s", runtime.GOARCH)
	}

	if platform.Container {
		if _, err := os.Stat("/dev/net/tun"); err != nil {
			return errors.New("containerized environment requires /dev/net/tun to be available")
		}
	}

	return nil
}

func (d *Detector) Detect() (Platform, error) {
	content, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return Platform{}, fmt.Errorf("read /etc/os-release: %w", err)
	}

	lines := parseKeyValues(string(content))
	id := strings.ToLower(lines["ID"])
	version := parseVersion(lines["VERSION_ID"])

	platform := Platform{
		OS:      id,
		Version: version,
	}

	switch id {
	case "ubuntu":
		if version < 22 {
			return Platform{}, errors.New("ubuntu 22.04 or higher is required")
		}
		platform.PackageManager = "apt"
	case "debian":
		if version < 11 {
			return Platform{}, errors.New("debian 11 or higher is required")
		}
		platform.PackageManager = "apt"
	case "fedora":
		platform.PackageManager = "dnf"
	case "centos", "rocky", "almalinux":
		if version < 9 {
			return Platform{}, errors.New("centos/rocky/almalinux 9 or higher is required")
		}
		platform.PackageManager = "dnf"
	default:
		return Platform{}, fmt.Errorf("unsupported distribution: %s", id)
	}

	if _, err := os.Stat("/run/.containerenv"); err == nil {
		platform.Container = true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		platform.Container = true
	}

	return platform, nil
}

func parseKeyValues(content string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		if !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		result[parts[0]] = strings.Trim(parts[1], `"`)
	}
	return result
}

func parseVersion(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	parts := strings.Split(value, ".")
	number, _ := strconv.Atoi(parts[0])
	return number
}

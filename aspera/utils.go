package aspera

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"google.golang.org/grpc"
)

const (
	defaultAddress = "127.0.0.1"
	defaultPort    = 55002
)

// tokenCredentials attaches the daemon authentication token as gRPC metadata
// on every call.
type tokenCredentials struct {
	token string
}

func (t tokenCredentials) GetRequestMetadata(_ context.Context, _ ...string) (map[string]string, error) {
	return map[string]string{"api_key": t.token}, nil
}

// The token must never be sent over a connection without TLS.
func (tokenCredentials) RequireTransportSecurity() bool { return true }

// daemonTokenPath is where the daemon token is kept.
func daemonTokenPath() string {
	return filepath.Join(SDKDir(), "daemon.token")
}

// daemonConfigPath is the daemon's default config file.
func daemonConfigPath() string {
	return filepath.Join(SDKDir(), "config", "asperatransferd.json")
}

// daemonAddressAndPort returns the address and port configured in asperatransferd.json,
// or the default values (127.0.0.1 and 55002) if not specified or config cannot be read.
func daemonAddressAndPort() (string, int) {
	address := defaultAddress
	port := defaultPort

	data, err := os.ReadFile(daemonConfigPath())
	if err == nil {
		var raw map[string]interface{}
		if err := json.Unmarshal(data, &raw); err == nil {
			if a, ok := raw["address"].(string); ok && strings.TrimSpace(a) != "" {
				address = strings.TrimSpace(a)
			}
			if p, ok := raw["port"]; ok {
				switch v := p.(type) {
				case float64:
					if v > 0 && v < 65536 {
						port = int(v)
					}
				case int:
					if v > 0 && v < 65536 {
						port = v
					}
				case string:
					if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed > 0 && parsed < 65536 {
						port = parsed
					}
				}
			}
		}
	}
	return address, port
}

func SDKDir() string {
	if sdk_path, ok := os.LookupEnv("ASPERA_SDK_PATH"); ok {
		return sdk_path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".aspera_sdk")
}

func TransferdBinPath() string {
	daemonName := "asperatransferd"
	if runtime.GOOS == "windows" {
		daemonName = "asperatransferd.exe"
	}
	return filepath.Join(SDKDir(), "bin", daemonName)
}

func GetSDKDownloadURL() (url string, platform string, err error) {
	platform, ext, err := getSDKAttributes(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return
	}
	url = fmt.Sprintf("%s/%s/%s-%s-%s.%s", prefix, version, platform, version, commit, ext)
	return
}

func getSDKAttributes(os, arch string) (platform string, ext string, err error) {
	platforms := map[string][]string{
		"darwin":  {"amd64", "arm64"},
		"linux":   {"amd64", "ppc64le", "s390x"},
		"windows": {"amd64"},
		"aix":     {"ppc64"},
	}

	ext = "tar.gz"

	if archs, ok := platforms[os]; ok {
		for _, a := range archs {
			if a == arch {
				if os == "darwin" {
					os = "macos"
					ext = "zip"
				}
				if os == "windows" {
					ext = "zip"
				}
				return fmt.Sprintf("%s-%s", os, arch), ext, nil
			}
		}
	}
	return "", "", fmt.Errorf("unsupported platform: %s-%s", os, arch)

}

// defaultConnection dials transferd over TLS, creating or renewing the
// per-user certificate first if needed.
func defaultConnection(token string) (*grpc.ClientConn, error) {
	addr, port := daemonAddressAndPort()
	certPath, _, err := ensureTLSMaterial(tlsDir(), tlsCertValidity, tlsRenewBefore)
	if err != nil {
		return nil, err
	}
	return dialTLS(net.JoinHostPort(addr, strconv.Itoa(port)), certPath, token)
}

package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type DatabaseConfig struct {
	Host     string
	Port     uint16
	User     string
	Password string
	Name     string
	SSLMode  string
}

type Config struct {
	HTTPAddr string
	AESKey   []byte
	Database DatabaseConfig
}

func Load() (Config, error) {
	portText := strings.TrimPrefix(strings.TrimSpace(os.Getenv("PORT")), ":")
	if portText == "" {
		portText = "8080"
	}
	httpPort, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || httpPort == 0 {
		return Config{}, fmt.Errorf("PORT must be a number from 1 to 65535")
	}
	host, err := required("DB_HOST")
	if err != nil {
		return Config{}, err
	}
	dbPortText, err := required("DB_PORT")
	if err != nil {
		return Config{}, err
	}
	dbPort, err := strconv.ParseUint(dbPortText, 10, 16)
	if err != nil || dbPort == 0 {
		return Config{}, fmt.Errorf("DB_PORT must be a number from 1 to 65535")
	}
	user, err := required("DB_USER")
	if err != nil {
		return Config{}, err
	}
	password, err := required("DB_PASSWORD")
	if err != nil {
		return Config{}, err
	}
	name, err := required("DB_NAME")
	if err != nil {
		return Config{}, err
	}
	sslMode := strings.TrimSpace(os.Getenv("DB_SSLMODE"))
	if sslMode == "" {
		sslMode = "disable"
	}
	switch sslMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return Config{}, fmt.Errorf("DB_SSLMODE has an unsupported value")
	}
	aesKey, err := required("AES_KEY")
	if err != nil {
		return Config{}, err
	}
	if n := len([]byte(aesKey)); n != 16 && n != 24 && n != 32 {
		return Config{}, fmt.Errorf("AES_KEY must contain exactly 16, 24, or 32 bytes")
	}
	return Config{HTTPAddr: fmt.Sprintf(":%d", httpPort), AESKey: []byte(aesKey), Database: DatabaseConfig{Host: host, Port: uint16(dbPort), User: user, Password: password, Name: name, SSLMode: sslMode}}, nil
}

func required(key string) (string, error) {
	value := os.Getenv(key)
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%s is required", key)
	}
	if key != "DB_PASSWORD" {
		value = strings.TrimSpace(value)
	}
	return value, nil
}

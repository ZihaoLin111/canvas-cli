package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"canvas-cli/internal/canvas"

	"github.com/joho/godotenv"
	"go.yaml.in/yaml/v3"
)

const (
	baseURLKey = "CANVAS_BASE_URL"
	tokenKey   = "CANVAS_API_TOKEN"
)

type Config struct {
	BaseURL  string `yaml:"base_url"`
	APIToken string `yaml:"api_token"`
}

// Load reads the working directory and user configuration without changing the environment.
func Load() (Config, error) {
	dir, err := os.Getwd()
	if err != nil {
		return Config{}, errors.New("could not determine the working directory for .env")
	}
	home, _ := os.UserHomeDir()
	return load(dir, home, os.LookupEnv)
}

func load(dir, home string, lookup func(string) (string, bool)) (Config, error) {
	global, err := readGlobal(home)
	if err != nil {
		return Config{}, err
	}
	local, err := godotenv.Read(filepath.Join(dir, ".env"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, errors.New("could not read .env as a dotenv file")
	}

	baseURL, baseFromEnv := lookup(baseURLKey)
	localURL, baseFromLocal := local[baseURLKey]
	if !baseFromEnv {
		baseURL = global.BaseURL
		if baseFromLocal {
			baseURL = localURL
		}
	}
	token, tokenFromEnv := lookup(tokenKey)
	localToken, tokenFromLocal := local[tokenKey]
	if !tokenFromEnv {
		token = global.APIToken
		if tokenFromLocal {
			token = localToken
		}
	}

	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return Config{}, errors.New("CANVAS_BASE_URL is required")
	}
	normalized, err := canvas.ParseBaseURL(baseURL)
	if err != nil {
		return Config{}, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return Config{}, errors.New("CANVAS_API_TOKEN is required")
	}
	if !canvas.ValidToken(token) {
		return Config{}, errors.New("CANVAS_API_TOKEN must contain only visible ASCII characters without spaces")
	}
	if !baseFromEnv && baseFromLocal && (tokenFromEnv || !tokenFromLocal) {
		globalURL, _ := canvas.ParseBaseURL(global.BaseURL)
		if !canvas.SameOrigin(normalized, globalURL) {
			return Config{}, errors.New("local .env cannot choose the Canvas origin for an inherited token without matching credentials; configure the URL and token together")
		}
	}
	return Config{BaseURL: normalized.String(), APIToken: token}, nil
}

func readGlobal(home string) (Config, error) {
	if home == "" {
		return Config{}, nil
	}
	file, err := os.Open(filepath.Join(home, ".config", "canvas-cli", "config.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, errors.New("could not read ~/.config/canvas-cli/config.yaml")
	}
	defer file.Close()

	var cfg Config
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	err = decoder.Decode(&cfg)
	if errors.Is(err, io.EOF) {
		return cfg, nil
	}
	if err != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return Config{}, errors.New("invalid YAML in ~/.config/canvas-cli/config.yaml; expected one document with base_url and api_token")
	}
	return cfg, nil
}

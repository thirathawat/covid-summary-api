package main

import (
	"errors"
	"net"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type config struct {
	addr   string
	source string
}

func readConfig() (config, error) {
	file, err := godotenv.Read()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return config{}, errors.New("cannot read or parse .env")
	}
	value := func(key, fallback string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		if v, ok := file[key]; ok {
			return v
		}
		return fallback
	}

	port, err := strconv.ParseUint(value("PORT", "8080"), 10, 16)
	if err != nil || port == 0 {
		return config{}, errors.New("PORT must be between 1 and 65535")
	}
	return config{
		addr:   net.JoinHostPort(value("HOST", ""), strconv.FormatUint(port, 10)),
		source: value("COVID_URL", "https://static.wongnai.com/devinterview/covid-cases.json"),
	}, nil
}

package infra

import (
	"crypto/tls"
	"strconv"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	redisv9 "github.com/redis/go-redis/v9"
)

type SwitchboardRedis struct {
	// Stream is the client of RedisConfig.SwitchboardDB: go-common svcstream reads the messages Switchboard sends to this
	// service from it, and go-common pushstream writes the ws-gateway shard streams to it (requires go-redis v9).
	Stream *redisv9.Client
}

func NewSwitchboardRedis(config model.Env) *SwitchboardRedis {
	envRedis := config.RedisConfig

	options := &redisv9.Options{
		Addr:     envRedis.Host + ":" + strconv.Itoa(envRedis.Port),
		Password: envRedis.Password,
		DB:       envRedis.SwitchboardDB,
	}

	if envRedis.TLS {
		options.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}
	}

	return &SwitchboardRedis{Stream: redisv9.NewClient(options)}
}

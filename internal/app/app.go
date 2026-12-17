package app

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/controller"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/cron"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/server"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/service"
	"go.uber.org/fx"
)

func NewServer(additionalOpts ...fx.Option) *fx.App {
	envConfig := model.NewEnv()
	baseOpts := []fx.Option{
		fx.WithLogger(log.FxLogger), // fx events at DEBUG (failures ERROR) through the service logger
		fx.Supply(envConfig),
		infra.Module(),
		controller.Module(),
		repo.Module(),
		service.Module(),
		server.Module(),
		cron.Module(),
	}

	return fx.New(append(baseOpts, additionalOpts...)...)
}

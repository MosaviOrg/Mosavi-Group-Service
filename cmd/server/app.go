package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

func Run() {
	app.NewServer(fx.Invoke(run)).Run()
}

func run(lc fx.Lifecycle, app *gin.Engine, config model.Env) {
	srv := &http.Server{
		Addr:              config.Basic.HttpAddress,
		Handler:           app,
		ReadHeaderTimeout: constants.HTTPReadHeaderTimeout, // Fix gosec G112: prevent Slowloris attacks
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			log.Infof(constants.ServerStarting, srv.Addr)
			go func() {
				if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Fatalf(constants.ServerListenError, err)
				}
			}()
			return nil
		},
		OnStop: func(shutdownCtx context.Context) error {
			log.Infof(constants.ServerShuttingDown)
			ctx, cancel := context.WithTimeout(shutdownCtx, constants.HTTPShutdownTimeout)
			defer cancel()
			if err := srv.Shutdown(ctx); err != nil {
				log.Errorf(constants.ServerShutdownError, log.SafeErr(err))
				return err
			}
			log.Infof(constants.ServerShutdownComplete)
			return nil
		},
	})
}

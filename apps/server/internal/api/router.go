package api

import (
	"net/http"

	"github.com/pocketbase/pocketbase/core"

	"github.com/KevinBonnoron/sirene/apps/server/internal/appconfig"
	"github.com/KevinBonnoron/sirene/apps/server/internal/auth"
	"github.com/KevinBonnoron/sirene/apps/server/internal/config"
)

func Register(se *core.ServeEvent, d *Deps) {
	g := se.Router.Group("/api")
	g.Bind(auth.Envelope(), auth.Resolve(d.Keys))

	g.GET("/version", func(e *core.RequestEvent) error {
		return e.JSON(http.StatusOK, map[string]string{"version": config.Version, "name": "sirene"})
	})
	g.GET("/setup/status", func(e *core.RequestEvent) error {
		count, err := e.App.CountRecords("users")
		if err != nil {
			return err
		}
		enabled, err := d.AppConfig.Bool(appconfig.RegistrationEnabled, true)
		if err != nil {
			return err
		}
		return e.JSON(http.StatusOK, map[string]bool{
			"needsSetup":          count == 0,
			"registrationEnabled": enabled,
			"desktop":             d.DesktopSecret != "",
		})
	})

	registerAuth(g, d)
	registerCliAuthPublic(g, d)
	registerInferenceServersPublic(g, d)
	registerInvitationsPublic(g, d)
	registerOpenAPI(g)

	p := g.Group("")
	p.Bind(auth.RequireUser(), auth.RequireCurrentPassword())

	registerCliAuthProtected(p, d)
	registerMe(p, d)
	registerUsers(p)
	registerInvitations(p, d)
	registerAPIKeys(p, d)
	registerAppSettings(p, d)
	registerInstance(p, d)
	registerInferenceServers(p, d)
	registerEvents(p, d)
	registerJobs(p, d)
	registerModels(p, d)
	registerGenerate(p, d)
	registerGenerations(p, d)
	registerVoices(p, d)
	registerSessions(p, d)
	registerTranscribe(p, d)
	registerVoiceDesigner(p, d)
}

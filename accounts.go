package main

import (
	"context"
	"path/filepath"

	"github.com/Khaym03/REG/internal/auth"
	c "github.com/Khaym03/REG/internal/constants"
	"github.com/Khaym03/REG/internal/event"
	"github.com/Khaym03/REG/internal/mediator"
	"github.com/Khaym03/REG/internal/repo"
	"github.com/Khaym03/REG/utils"
	log "github.com/sirupsen/logrus"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	usersFilename = "users.json"
)

type AccountsAPI struct {
	ctx            context.Context
	service        *auth.AccountService
	sessionManager mediator.SessionMediator
}

func NewAccountsAPI(sm mediator.SessionMediator, eventBus event.Bus) *AccountsAPI {
	userFilePath := filepath.Join(utils.BaseDir(), usersFilename)

	persistence := repo.NewJSONPersistence(
		userFilePath,
		func() []auth.RegisterUsers { return nil },
	)
	store := repo.NewJSONStore(persistence)

	return &AccountsAPI{
		service: auth.NewAccountService(
			auth.NewLoginScraper(eventBus),
			store,
			auth.NewKeyringSecretStore(c.AppName),
		),
		sessionManager: sm,
	}
}

func (api *AccountsAPI) ServiceStartup(
	ctx context.Context,
	_ application.ServiceOptions,
) error {
	api.ctx = ctx
	return nil
}

func (api *AccountsAPI) AuthUser(user auth.User) error {
	if ok, err := api.service.TryLocalLogin(user); err != nil {
		return err
	} else if ok {
		return nil
	}

	s, err := api.sessionManager.Create(api.ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := api.sessionManager.DeleteSession(s.ID()); err != nil {
			log.WithError(err).Warn("failed to delete auth session")
		}
	}()

	if err := api.service.AuthUser(api.ctx, user, s); err != nil {
		return err
	}

	if err := api.sessionManager.Logout(api.ctx, s); err != nil {
		log.WithError(err).Warn("failed to logout after auth")
	}

	return nil
}

func (api *AccountsAPI) GetRegisterUsers() ([]auth.RegisterUsers, error) {
	return api.service.GetRegisterUsers()
}

func (api *AccountsAPI) GetUserPassword(username string) (auth.User, error) {
	return api.service.GetUserPassword(username)
}

func (api *AccountsAPI) UpdateUser(user auth.RegisterUsers) error {
	return api.service.UpdateUser(user)
}

func (api *AccountsAPI) CurrentUser() *auth.RegisterUsers {
	return api.service.CurrentUser()
}

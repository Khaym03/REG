package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	c "github.com/Khaym03/REG/internal/constants"
	"github.com/Khaym03/REG/internal/repo"
	"github.com/Khaym03/REG/internal/session"
	log "github.com/sirupsen/logrus"
	"github.com/zalando/go-keyring"
)

type RegisterUsers struct {
	Username string `json:"username"`
	LastUse  bool   `json:"last_use"`
	Logged   bool   `json:"logged"`
}

// SecretStore abstracts credential persistence (OS keyring in production,
// in-memory map in tests) so tests never mutate the host machine's keychain.
type SecretStore interface {
	Set(username, secret string) error
	Get(username string) (string, error)
}

type KeyringSecretStore struct {
	service string
}

func NewKeyringSecretStore(service string) KeyringSecretStore {
	return KeyringSecretStore{service: service}
}

func (k KeyringSecretStore) Set(username, secret string) error {
	return keyring.Set(k.service, username, secret)
}

func (k KeyringSecretStore) Get(username string) (string, error) {
	return keyring.Get(k.service, username)
}

type AccountService struct {
	auth    AuthService
	store   *repo.JSONStore[[]RegisterUsers]
	secrets SecretStore
}

func NewAccountService(
	auth AuthService,
	store *repo.JSONStore[[]RegisterUsers],
	secrets SecretStore,
) *AccountService {
	if secrets == nil {
		secrets = NewKeyringSecretStore(c.AppName)
	}

	return &AccountService{
		auth:    auth,
		store:   store,
		secrets: secrets,
	}
}

// TryLocalLogin authenticates a previously registered user against their stored
// secret without opening a browser session. It returns (false, nil) when the
// user is unknown or the password does not match (e.g., changed remotely), so
// the caller can fall back to remote authentication.
func (a *AccountService) TryLocalLogin(user User) (bool, error) {
	if err := user.Validate(); err != nil {
		return false, err
	}

	exists, err := a.hasUser(user.Username)
	if err != nil {
		return false, fmt.Errorf("check registered user: %w", err)
	}
	if !exists {
		return false, nil
	}

	storedSecret, err := a.secrets.Get(user.Username)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("read stored secret: %w", err)
	}

	if subtle.ConstantTimeCompare([]byte(storedSecret), []byte(user.Password)) != 1 {
		return false, nil
	}

	if err := a.activateUser(user.Username); err != nil {
		return false, fmt.Errorf("activate user: %w", err)
	}

	return true, nil
}

// AuthUser authenticates the user locally if possible, otherwise verifies
// credentials remotely using sess and persists the account on success.
// The caller owns sess and is responsible for logging out / closing it.
func (a *AccountService) AuthUser(
	ctx context.Context,
	user User,
	sess session.Session,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if ok, err := a.TryLocalLogin(user); err != nil {
		return err
	} else if ok {
		return nil
	}

	if err := a.auth.Login(ctx, sess, user); err != nil {
		return fmt.Errorf("auth login: %w", err)
	}

	if err := a.StoreUserSecret(user); err != nil {
		return fmt.Errorf("store user secret: %w", err)
	}

	return nil
}

func (a *AccountService) StoreUserSecret(user User) error {
	if err := user.Validate(); err != nil {
		return err
	}

	if err := a.secrets.Set(user.Username, user.Password); err != nil {
		return fmt.Errorf("set keyring secret: %w", err)
	}

	return a.activateUser(user.Username)
}

func (a *AccountService) GetUserPassword(username string) (User, error) {
	secret, err := a.secrets.Get(username)
	if err != nil {
		return User{}, fmt.Errorf("get user password: %w", err)
	}
	return User{Username: username, Password: secret}, nil
}

func (a *AccountService) GetRegisterUsers() ([]RegisterUsers, error) {
	var users []RegisterUsers
	err := a.store.View(func(data []RegisterUsers) error {
		users = data
		return nil
	})
	return users, err
}

func (a *AccountService) UpdateUser(user RegisterUsers) error {
	return a.store.Update(func(users *[]RegisterUsers) error {
		idx := findUserIndex(*users, user.Username)
		if idx == -1 {
			return nil
		}

		if user.Logged {
			clearActiveFlags(*users)
		}

		(*users)[idx] = user
		return nil
	})
}

func (a *AccountService) CurrentUser() *RegisterUsers {
	var current *RegisterUsers
	err := a.store.View(func(users []RegisterUsers) error {
		for i := range users {
			if users[i].Logged {
				u := users[i]
				current = &u
				return nil
			}
		}
		return nil
	})
	if err != nil {
		log.WithError(err).Error("failed to load current user")
	}
	return current
}

func (a *AccountService) hasUser(username string) (bool, error) {
	var found bool
	err := a.store.View(func(users []RegisterUsers) error {
		found = findUserIndex(users, username) != -1
		return nil
	})
	return found, err
}

func (a *AccountService) activateUser(username string) error {
	return a.store.Update(func(users *[]RegisterUsers) error {
		upsertAndActivate(users, username)
		return nil
	})
}

// --- Pure domain helpers (enforce the single-active-user invariant) ---

func findUserIndex(users []RegisterUsers, username string) int {
	for i := range users {
		if users[i].Username == username {
			return i
		}
	}
	return -1
}

func clearActiveFlags(users []RegisterUsers) {
	for i := range users {
		users[i].Logged = false
		users[i].LastUse = false
	}
}

func upsertAndActivate(users *[]RegisterUsers, username string) {
	clearActiveFlags(*users)

	if idx := findUserIndex(*users, username); idx != -1 {
		(*users)[idx].Logged = true
		(*users)[idx].LastUse = true
		return
	}

	*users = append(*users, RegisterUsers{
		Username: username,
		Logged:   true,
		LastUse:  true,
	})
}

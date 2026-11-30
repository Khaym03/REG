package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Khaym03/REG/internal/event"
	"github.com/Khaym03/REG/internal/repo"
	"github.com/Khaym03/REG/internal/session"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/joho/godotenv"
	"github.com/stretchr/testify/suite"
	"github.com/zalando/go-keyring"
)

type memorySecretStore struct {
	secrets map[string]string
}

func newMemorySecretStore() *memorySecretStore {
	return &memorySecretStore{secrets: make(map[string]string)}
}

func (m *memorySecretStore) Set(username, secret string) error {
	m.secrets[username] = secret
	return nil
}

func (m *memorySecretStore) Get(username string) (string, error) {
	secret, ok := m.secrets[username]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return secret, nil
}

type fakeAuthService struct {
	loginCalls int
	loginErr   error
}

func (f *fakeAuthService) Login(_ context.Context, _ session.Session, _ User) error {
	f.loginCalls++
	return f.loginErr
}

func (f *fakeAuthService) Logout(_ context.Context, _ session.Session) error {
	return nil
}

type AccountServiceSuite struct {
	suite.Suite

	auth    *fakeAuthService
	secrets *memorySecretStore
	service *AccountService
}

func (s *AccountServiceSuite) SetupTest() {
	p := repo.NewJSONPersistence(
		filepath.Join(s.T().TempDir(), "test_store_user.json"),
		func() []RegisterUsers { return nil },
	)

	s.auth = &fakeAuthService{}
	s.secrets = newMemorySecretStore()
	s.service = NewAccountService(s.auth, repo.NewJSONStore(p), s.secrets)
}

func (s *AccountServiceSuite) TestAuthUser_RemoteAndLocalFlow() {
	ctx := s.T().Context()
	alice := User{Username: "alice", Password: "secret"}

	// First login: unknown user -> must verify remotely and persist.
	err := s.service.AuthUser(ctx, alice, nil)
	s.Require().NoError(err)
	s.Assert().Equal(1, s.auth.loginCalls)

	cur := s.service.CurrentUser()
	s.Require().NotNil(cur)
	s.Assert().Equal("alice", cur.Username)
	s.Assert().True(cur.Logged)
	s.Assert().True(cur.LastUse)

	// Second login with matching password -> succeeds locally without remote call.
	ok, err := s.service.TryLocalLogin(alice)
	s.Require().NoError(err)
	s.Assert().True(ok)
	s.Assert().Equal(1, s.auth.loginCalls)

	// Wrong password for known user -> does NOT bypass authentication.
	ok, err = s.service.TryLocalLogin(User{Username: "alice", Password: "wrong"})
	s.Require().NoError(err)
	s.Assert().False(ok)
}

func (s *AccountServiceSuite) TestSingleActiveUserInvariant() {
	ctx := s.T().Context()

	s.Require().NoError(s.service.AuthUser(ctx, User{Username: "alice", Password: "p1"}, nil))
	s.Require().NoError(s.service.AuthUser(ctx, User{Username: "bob", Password: "p2"}, nil))

	users, err := s.service.GetRegisterUsers()
	s.Require().NoError(err)
	s.Require().Len(users, 2)

	var loggedCount, lastUseCount int
	for _, u := range users {
		if u.Logged {
			loggedCount++
		}
		if u.LastUse {
			lastUseCount++
		}
	}

	s.Assert().Equal(1, loggedCount, "only one user may be logged in at a time")
	s.Assert().Equal(1, lastUseCount, "only one user may be marked as last used")
	s.Assert().Equal("bob", s.service.CurrentUser().Username)
}

func (s *AccountServiceSuite) TestAuthUser_RemoteFailureDoesNotPersist() {
	s.auth.loginErr = errors.New("invalid credentials")

	err := s.service.AuthUser(s.T().Context(), User{Username: "eve", Password: "bad"}, nil)
	s.Require().Error(err)

	users, err := s.service.GetRegisterUsers()
	s.Require().NoError(err)
	s.Assert().Empty(users)
	s.Assert().Nil(s.service.CurrentUser())
}

func (s *AccountServiceSuite) TestStoreUserSecret() {
	tests := []struct {
		name    string
		user    User
		wantErr bool
	}{
		{
			name: "happy path",
			user: User{
				Username: "test",
				Password: "1234",
			},
		},
		{
			name:    "invalid user",
			user:    User{},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		s.Run(tt.name, func() {
			err := s.service.StoreUserSecret(tt.user)

			if tt.wantErr {
				s.Require().Error(err)
			} else {
				s.Require().NoError(err)
			}
		})
	}
}

func (s *AccountServiceSuite) TestGetUserPassword() {
	user := User{
		Username: "test",
		Password: "1234",
	}

	err := s.service.StoreUserSecret(user)
	s.Require().NoError(err)

	usr, err := s.service.GetUserPassword(user.Username)
	s.Require().NoError(err)
	s.Assert().Equal(user, usr)
}

func (s *AccountServiceSuite) TestAuthUser_E2E() {
	if os.Getenv("REG_E2E") != "1" {
		s.T().Skip("Skipping rod-based tests; set REG_E2E=1 to run")
	}

	envPath, _ := filepath.Abs("../../.env")
	s.Require().NoError(godotenv.Load(envPath))

	p := repo.NewJSONPersistence(
		filepath.Join(s.T().TempDir(), "test_e2e_user.json"),
		func() []RegisterUsers { return nil },
	)
	e2eService := NewAccountService(
		NewLoginScraper(event.NewFakeBus()),
		repo.NewJSONStore(p),
		newMemorySecretStore(),
	)

	datadir := "rod_test_data"
	rootDir := filepath.Join(s.T().TempDir(), datadir)

	l := launcher.New().
		Headless(os.Getenv("REG_HEADLESS") == "1").
		Devtools(false).
		Leakless(false).
		UserDataDir(filepath.Join(rootDir, datadir))

	b := rod.New().
		Context(s.T().Context()).
		ControlURL(l.MustLaunch()).
		Trace(os.Getenv("REG_ROD_VERBOSE") == "1").
		MustConnect()

	rodSess := session.NewRodSession(b.MustPage(), event.NewFakeBus())
	defer func() {
		s.Require().NoError(rodSess.Close())
	}()

	user := User{
		Username: os.Getenv("REG_TEST_USERNAME"),
		Password: os.Getenv("REG_TEST_PASSWORD"),
	}
	s.Require().NoError(e2eService.AuthUser(s.T().Context(), user, rodSess))

	users, err := e2eService.GetRegisterUsers()
	s.Require().NoError(err)
	s.Assert().Len(users, 1)
}

func TestAccountServiceSuite(t *testing.T) {
	suite.Run(t, new(AccountServiceSuite))
}

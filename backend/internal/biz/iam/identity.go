package iam

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"poncis/backend/internal/biz"
)

type Account struct {
	ID            int64
	Name          string
	Email         string
	Disabled      bool
	Admin         bool
	IsPlaceholder bool
}
type Credentials struct {
	Account    Account
	Hash       string
	Scheme     string
	NeedsReset bool
}

const PasswordPBKDF2SHA256 = "pbkdf2_sha256"

type Session struct {
	Hash      []byte
	ExpiresAt time.Time
}
type NewAccount struct {
	Name         string
	Email        string
	PasswordHash string
	Admin        bool
}
type CreateAccountCommand struct {
	Name     string
	Email    string
	Password string
	Admin    bool
}
type UpdateAccountCommand struct {
	ID       int64
	Disabled *bool
	Password *string
	Admin    *bool
}
type ProfileCommand struct {
	Name            *string
	Email           *string
	CurrentPassword string
}
type PasswordCommand struct {
	CurrentPassword string
	Password        string
}
type LoginResult struct {
	Account   Account
	Token     string
	ExpiresAt time.Time
}

type PasswordCodec interface {
	Hash(string) (string, error)
	Matches(string, string) bool
}
type SessionCodec interface {
	Mint() (string, []byte, error)
	Digest(string) []byte
}
type AccountWriter interface {
	Account(context.Context, int64) (Credentials, error)
	StoreAccount(context.Context, Credentials) (Account, error)
}
type IdentityRepository interface {
	Credentials(context.Context, string) (Credentials, error)
	IssueSession(context.Context, Credentials, Session) (Account, error)
	Authenticate(context.Context, []byte) (Account, error)
	EndSession(context.Context, []byte) error
	CreateAccount(context.Context, NewAccount) (Account, error)
	Accounts(context.Context, biz.Page) ([]Account, error)
	Within(context.Context, func(AccountWriter) error) error
}
type IdentityService struct {
	repository IdentityRepository
	passwords  PasswordCodec
	sessions   SessionCodec
}

func NewIdentityService(repository IdentityRepository, passwords PasswordCodec, sessions SessionCodec) (*IdentityService, error) {
	if repository == nil || passwords == nil || sessions == nil {
		return nil, errors.New("identity service requires repository and credential codecs")
	}
	return &IdentityService{repository: repository, passwords: passwords, sessions: sessions}, nil
}

// Usable reports whether the credentials can authenticate a request at all: a disabled or
// placeholder account, a pending reset and an unknown scheme are never usable.
func (c Credentials) Usable() bool {
	return c.Account.ID > 0 && !c.Account.Disabled && !c.Account.IsPlaceholder && !c.NeedsReset &&
		c.Scheme == PasswordPBKDF2SHA256
}

// ValidateAccount applies the stored name and address rules. The address is stored lower-case and
// must be the parsed address itself, not a display name carrying one.
func ValidateAccount(name string, email string) error {
	invalid := &biz.Error{Code: biz.CodeInvalid, Message: "Valid name and email required"}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || utf8.RuneCountInString(name) > 100 {
		return invalid
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return invalid
	}
	return nil
}

// ValidatePassword applies the policy for new and replacement passwords, not existing logins.
func ValidatePassword(password string) error {
	for _, character := range password {
		if character < '!' || character > '~' {
			return &biz.Error{Code: biz.CodeInvalid, Message: "密码只允许英文字母、数字和常见半角符号，不含空格。"}
		}
	}
	characters := utf8.RuneCountInString(password)
	if characters < 6 || characters > 16 {
		return &biz.Error{Code: biz.CodeInvalid, Message: "密码长度应为 6 到 16 个字符。"}
	}
	return nil
}

// Login verifies the stored password without rewriting its hash when issuing a session.
// Unknown or unusable credentials still reach a comparison; storage failures stay distinguishable.
func (s *IdentityService) Login(ctx context.Context, email string, password string) (LoginResult, error) {
	unauthorized := &biz.Error{Code: biz.CodeUnauthorized, Message: "Invalid email or password"}
	if len(password) > 1024 || len(email) > 254 {
		return LoginResult{}, unauthorized
	}
	credentials, err := s.repository.Credentials(ctx, email)
	switch {
	case err == nil:
	case notFound(err):
		// An unknown account still reaches the comparison below, so neither the answer nor its
		// cost reveals whether the address exists.
		credentials = Credentials{}
	default:
		return LoginResult{}, err
	}
	hash := credentials.Hash
	usable := credentials.Usable()
	if !usable {
		hash = ""
	}
	if !s.passwords.Matches(hash, password) || !usable {
		return LoginResult{}, unauthorized
	}
	token, digest, err := s.sessions.Mint()
	if err != nil {
		return LoginResult{}, err
	}
	expires := time.Now().UTC().Add(24 * time.Hour)
	account, err := s.repository.IssueSession(ctx, credentials, Session{Hash: digest, ExpiresAt: expires})
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Account: account, Token: token, ExpiresAt: expires}, nil
}

// Authenticate resolves one session token to its usable account. The token format is fixed, so a
// value that cannot be a token never reaches storage.
func (s *IdentityService) Authenticate(ctx context.Context, token string) (Account, error) {
	if len(token) != 43 {
		return Account{}, &biz.Error{Code: biz.CodeUnauthorized, Message: "Session expired or invalid"}
	}
	return s.repository.Authenticate(ctx, s.sessions.Digest(token))
}

// Logout ends one session; ending an already ended session is not an error.
func (s *IdentityService) Logout(ctx context.Context, token string) error {
	return s.repository.EndSession(ctx, s.sessions.Digest(token))
}

// CreateAccount is an administrative command: only a server-authenticated administrator may create
// an account, and the address is stored lower-case.
func (s *IdentityService) CreateAccount(ctx context.Context, actor biz.Actor, in CreateAccountCommand) (Account, error) {
	if !actor.Admin {
		return Account{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if err := ValidateAccount(in.Name, in.Email); err != nil {
		return Account{}, err
	}
	if err := ValidatePassword(in.Password); err != nil {
		return Account{}, err
	}
	hash, err := s.passwords.Hash(in.Password)
	if err != nil {
		return Account{}, err
	}
	return s.repository.CreateAccount(ctx, NewAccount{
		Name:         strings.TrimSpace(in.Name),
		Email:        strings.ToLower(strings.TrimSpace(in.Email)),
		PasswordHash: hash,
		Admin:        in.Admin,
	})
}

// Accounts lists accounts for administrators only, one row beyond the page so the cursor is a
// candidate rather than a visibility decision.
func (s *IdentityService) Accounts(ctx context.Context, actor biz.Actor, page biz.Page) (biz.PageResult[Account], error) {
	if !actor.Admin {
		return biz.PageResult[Account]{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if err := page.Validate(); err != nil {
		return biz.PageResult[Account]{}, err
	}
	rows, err := s.repository.Accounts(ctx, biz.Page{After: page.After, Limit: page.Limit + 1})
	if err != nil {
		return biz.PageResult[Account]{}, err
	}
	return biz.FinishPage(rows, page, func(account Account) int64 { return account.ID }), nil
}

// UpdateAccount lets an administrator manage an account's state, credentials and site authority.
// Self-service password changes use ChangePassword and require the current password.
func (s *IdentityService) UpdateAccount(ctx context.Context, actor biz.Actor, in UpdateAccountCommand) (Account, error) {
	if !actor.Admin {
		return Account{}, &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"}
	}
	if in.Disabled == nil && in.Password == nil && in.Admin == nil {
		return Account{}, &biz.Error{Code: biz.CodeInvalid, Message: "An account change is required"}
	}
	if in.Disabled != nil && in.ID == actor.ID && *in.Disabled {
		return Account{}, &biz.Error{Code: biz.CodeConflict, Message: "Cannot disable the current administrator"}
	}
	if in.Admin != nil && in.ID == actor.ID && !*in.Admin {
		return Account{}, &biz.Error{Code: biz.CodeConflict, Message: "Cannot revoke the current administrator"}
	}
	var passwordHash string
	if in.Password != nil {
		if err := ValidatePassword(*in.Password); err != nil {
			return Account{}, err
		}
		hash, err := s.passwords.Hash(*in.Password)
		if err != nil {
			return Account{}, err
		}
		passwordHash = hash
	}
	var updated Account
	err := s.repository.Within(ctx, func(w AccountWriter) error {
		credentials, err := w.Account(ctx, in.ID)
		if err != nil {
			return err
		}
		next := credentials
		if in.Disabled != nil {
			next.Account.Disabled = *in.Disabled
		}
		if in.Password != nil {
			if credentials.Account.IsPlaceholder {
				// A placeholder account has no credentials to set, and the old guarded update
				// answered exactly this way: the password write finds no account.
				return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found"}
			}
			next.Hash, next.Scheme, next.NeedsReset = passwordHash, PasswordPBKDF2SHA256, false
		}
		if in.Admin != nil {
			if *in.Admin && (!credentials.Usable() || !next.Usable()) {
				return &biz.Error{Code: biz.CodeInvalid, Message: "Only an account that can sign in may become an administrator"}
			}
			next.Account.Admin = *in.Admin
		}
		updated, err = w.StoreAccount(ctx, next)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return updated, nil
}

// EditProfile changes the caller's own name or address. A new address needs the current password,
// and its uniqueness is the database's answer rather than a second query.
func (s *IdentityService) EditProfile(ctx context.Context, actor biz.Actor, in ProfileCommand) (Account, error) {
	if in.Name == nil && in.Email == nil {
		return Account{}, &biz.Error{Code: biz.CodeInvalid, Message: "A name or email change is required"}
	}
	var updated Account
	err := s.repository.Within(ctx, func(w AccountWriter) error {
		credentials, err := w.Account(ctx, actor.ID)
		if err != nil {
			return err
		}
		if !credentials.Usable() {
			return &biz.Error{Code: biz.CodeForbidden, Message: "This account cannot be edited"}
		}
		next := credentials
		if in.Name != nil {
			next.Account.Name = strings.TrimSpace(*in.Name)
		}
		emailChanged := false
		if in.Email != nil {
			next.Account.Email = strings.ToLower(strings.TrimSpace(*in.Email))
			emailChanged = next.Account.Email != strings.ToLower(credentials.Account.Email)
		}
		if err = ValidateAccount(next.Account.Name, next.Account.Email); err != nil {
			return err
		}
		if emailChanged {
			// Changing the login address proves the writer with the current password; the product
			// sends no verification mail and does not claim ownership of the new address.
			if in.CurrentPassword == "" || !s.passwords.Matches(credentials.Hash, in.CurrentPassword) {
				return &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonCurrentPasswordIncorrect, Message: "Current password is incorrect"}
			}
		}
		updated, err = w.StoreAccount(ctx, next)
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return updated, nil
}

// ChangePassword replaces the caller's own credentials. The users trigger revokes every session of
// the account, so no session bookkeeping belongs here.
func (s *IdentityService) ChangePassword(ctx context.Context, actor biz.Actor, in PasswordCommand) error {
	if err := ValidatePassword(in.Password); err != nil {
		return err
	}
	return s.repository.Within(ctx, func(w AccountWriter) error {
		credentials, err := w.Account(ctx, actor.ID)
		if err != nil {
			return err
		}
		if !credentials.Usable() {
			return &biz.Error{Code: biz.CodeForbidden, Message: "This account cannot hold credentials"}
		}
		if in.CurrentPassword == "" || !s.passwords.Matches(credentials.Hash, in.CurrentPassword) {
			return &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonCurrentPasswordIncorrect, Message: "Current password is incorrect"}
		}
		hash, err := s.passwords.Hash(in.Password)
		if err != nil {
			return err
		}
		next := credentials
		next.Hash, next.Scheme, next.NeedsReset = hash, PasswordPBKDF2SHA256, false
		_, err = w.StoreAccount(ctx, next)
		return err
	})
}

// notFound reports the storage answer for an absent row, which login must answer as unauthorized
// without hiding a real storage failure.
func notFound(err error) bool {
	var business *biz.Error
	return errors.As(err, &business) && business.Code == biz.CodeNotFound
}

package iam

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/data/postgres"
	entmodel "poncis/backend/internal/data/postgres/ent"
	"poncis/backend/internal/data/postgres/ent/user"
	redisdata "poncis/backend/internal/data/redis"
)

type IdentityRepository struct {
	db     *pgxpool.Pool
	memory *redisdata.Store
}
type sessionValue struct {
	UserID int64 `json:"user_id"`
}
type accountWriter struct {
	tx       pgx.Tx
	memory   *redisdata.Store
	original *iam.Credentials
}

var _ iam.IdentityRepository = (*IdentityRepository)(nil)
var _ iam.AccountWriter = (*accountWriter)(nil)

func NewIdentityRepository(db *pgxpool.Pool, memory *redisdata.Store) (*IdentityRepository, error) {
	if db == nil {
		return nil, errors.New("identity repository requires a database pool")
	}
	return &IdentityRepository{db: db, memory: memory}, nil
}

// credentialsValue projects the account with its credential columns; those columns never leave
// this package.
func credentialsValue(row *entmodel.User) iam.Credentials {
	return iam.Credentials{
		Account:    accountValue(row),
		Hash:       row.PasswordHash,
		Scheme:     row.PasswordScheme,
		NeedsReset: row.NeedsReset,
	}
}

// accountValue projects the public account only.
func accountValue(row *entmodel.User) iam.Account {
	return iam.Account{
		ID:            row.ID,
		Name:          row.Name,
		Email:         row.Email,
		Disabled:      row.Disabled,
		Admin:         row.Admin,
		IsPlaceholder: row.IsPlaceholder,
	}
}

// Credentials reads the credentials of one address for login. An unknown address is not found, so
// the caller can answer it without pretending a storage failure was a wrong password.
func (r *IdentityRepository) Credentials(ctx context.Context, email string) (iam.Credentials, error) {
	row, err := postgres.ORM(r.db).User.Query().Where(user.EmailEqualFold(email)).Only(ctx)
	if err != nil {
		return iam.Credentials{}, postgres.StorageError(err)
	}
	return credentialsValue(row), nil
}

// IssueSession verifies the locked account before issuing disposable Redis authority. The same
// account lock serializes issuance with account-wide revocation during sensitive changes.
func (r *IdentityRepository) IssueSession(ctx context.Context, expected iam.Credentials, in iam.Session) (iam.Account, error) {
	if r.memory == nil {
		return iam.Account{}, sessionUnavailable()
	}
	if len(in.Hash) != 32 || !in.ExpiresAt.After(time.Now()) {
		return iam.Account{}, sessionUnauthorized()
	}
	var account iam.Account
	key := sessionKey(in.Hash)
	attempted := false
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		row, err := postgres.ORM(tx).User.Query().Where(user.IDEQ(expected.Account.ID)).ForUpdate().Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return sessionUnauthorized()
			}
			return err
		}
		current := credentialsValue(row)
		if !current.Usable() || current.Hash != expected.Hash || current.Scheme != expected.Scheme {
			return sessionUnauthorized()
		}
		ttl := time.Until(in.ExpiresAt)
		if ttl <= 0 {
			return sessionUnauthorized()
		}
		value, err := json.Marshal(sessionValue{UserID: row.ID})
		if err != nil {
			return err
		}
		attempted = true
		if err := r.memory.SetIndexed(ctx, sessionIndex(row.ID), key, value, ttl); err != nil {
			return sessionUnavailable()
		}
		account = current.Account
		return nil
	})
	if err != nil {
		if attempted {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = r.memory.DeleteIndexed(cleanup, sessionIndex(expected.Account.ID), key)
		}
		return iam.Account{}, postgres.StorageError(err)
	}
	return account, nil
}

// Authenticate resolves the Redis digest, then reads current account fields and eligibility.
// Sensitive account changes revoke all indexed session keys instead of persisting token state.
func (r *IdentityRepository) Authenticate(ctx context.Context, digest []byte) (iam.Account, error) {
	if r.memory == nil {
		return iam.Account{}, sessionUnavailable()
	}
	if len(digest) != 32 {
		return iam.Account{}, sessionUnauthorized()
	}
	key := sessionKey(digest)
	value, found, err := r.memory.Get(ctx, key)
	if err != nil {
		return iam.Account{}, sessionUnavailable()
	}
	if !found {
		return iam.Account{}, sessionUnauthorized()
	}
	var stored sessionValue
	if err := json.Unmarshal(value, &stored); err != nil || stored.UserID <= 0 {
		return iam.Account{}, sessionUnauthorized()
	}
	row, err := postgres.ORM(r.db).User.Query().Where(
		user.IDEQ(stored.UserID),
		user.DisabledEQ(false), user.IsPlaceholderEQ(false), user.NeedsResetEQ(false),
		user.PasswordSchemeEQ(iam.PasswordPBKDF2SHA256),
	).Only(ctx)
	if entmodel.IsNotFound(err) {
		return iam.Account{}, sessionUnauthorized()
	}
	if err != nil {
		return iam.Account{}, postgres.StorageError(err)
	}
	// Revocation precedes a sensitive account write. Confirm after reading PG so a revoked
	// token cannot inherit administrator authority committed between the two reads.
	alive, err := r.memory.Exists(ctx, []string{key})
	if err != nil {
		return iam.Account{}, sessionUnavailable()
	}
	if len(alive) != 1 || !alive[0] {
		return iam.Account{}, sessionUnauthorized()
	}
	return accountValue(row), nil
}

// EndSession removes one Redis session; an absent digest is already logged out.
func (r *IdentityRepository) EndSession(ctx context.Context, digest []byte) error {
	if r.memory == nil {
		return sessionUnavailable()
	}
	if len(digest) != 32 {
		return sessionUnauthorized()
	}
	key := sessionKey(digest)
	value, found, err := r.memory.Get(ctx, key)
	if err != nil {
		return sessionUnavailable()
	}
	if !found {
		return nil
	}
	var stored sessionValue
	if err := json.Unmarshal(value, &stored); err != nil || stored.UserID <= 0 {
		return sessionUnauthorized()
	}
	if err := r.memory.DeleteIndexed(ctx, sessionIndex(stored.UserID), key); err != nil {
		return sessionUnavailable()
	}
	return nil
}

func sessionIndex(userID int64) string { return "poncis:session:user:" + strconv.FormatInt(userID, 10) }
func sessionKey(digest []byte) string  { return "poncis:session:" + hex.EncodeToString(digest) }
func sessionUnauthorized() error {
	return &biz.Error{Code: biz.CodeUnauthorized, Message: "Session expired or invalid"}
}
func sessionUnavailable() error {
	// Do not propagate Redis command details: the key identifies a credential digest.
	return &biz.Error{Code: biz.CodeUnavailable, Message: "Session storage is unavailable"}
}

// CreateAccount stores a new account; the database owns the scheme, reset flag and placeholder
// flag, and a taken address is a conflict.
func (r *IdentityRepository) CreateAccount(ctx context.Context, in iam.NewAccount) (iam.Account, error) {
	client := postgres.ORM(r.db)
	row, err := client.User.Create().
		SetName(in.Name).
		SetEmail(strings.ToLower(in.Email)).
		SetPasswordHash(in.PasswordHash).
		SetAdmin(in.Admin).
		Save(ctx)
	if err != nil {
		return iam.Account{}, postgres.StorageError(err)
	}
	return accountValue(row), nil
}

// Accounts lists accounts by ascending identifier; the caller asked for one row beyond its page.
func (r *IdentityRepository) Accounts(ctx context.Context, page biz.Page) ([]iam.Account, error) {
	query := postgres.ORM(r.db).User.Query()
	if page.After != 0 {
		query = query.Where(user.IDGT(page.After))
	}
	rows, err := query.Order(user.ByID()).Limit(page.Limit).All(ctx)
	if err != nil {
		return nil, postgres.StorageError(err)
	}
	values := make([]iam.Account, 0, len(rows))
	for _, row := range rows {
		values = append(values, accountValue(row))
	}
	return values, nil
}

// Within binds one account command to a real transaction and classifies its failure once.
func (r *IdentityRepository) Within(ctx context.Context, command func(iam.AccountWriter) error) error {
	return postgres.StorageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return command(&accountWriter{tx: tx, memory: r.memory})
	}))
}

// Account locks one required account; a missing one is not found.
func (w *accountWriter) Account(ctx context.Context, id int64) (iam.Credentials, error) {
	w.original = nil
	row, err := postgres.ORM(w.tx).User.Query().Where(user.IDEQ(id)).ForUpdate().Only(ctx)
	if err != nil {
		return iam.Credentials{}, err
	}
	credentials := credentialsValue(row)
	w.original = &credentials
	return credentials, nil
}

// StoreAccount writes the account fields a person may change, plus the credential columns a
// password change replaces. The account is already locked by Account in this same transaction.
// Changed credentials, eligibility or administrator status revoke all Redis sessions first.
// If the SQL write later fails, conservative logout is allowed; no Redis failure permits a write.
func (w *accountWriter) StoreAccount(ctx context.Context, in iam.Credentials) (iam.Account, error) {
	if w.original == nil || w.original.Account.ID != in.Account.ID {
		return iam.Account{}, postgres.ErrInvalid("Account must be locked before saving")
	}
	old := *w.original
	if old.Hash != in.Hash || old.Scheme != in.Scheme || old.NeedsReset != in.NeedsReset || old.Account.Disabled != in.Account.Disabled || old.Account.Admin != in.Account.Admin {
		if w.memory == nil {
			return iam.Account{}, sessionUnavailable()
		}
		if err := w.memory.DeleteIndex(ctx, sessionIndex(in.Account.ID)); err != nil {
			return iam.Account{}, sessionUnavailable()
		}
	}
	row, err := postgres.ORM(w.tx).User.UpdateOneID(in.Account.ID).
		SetName(in.Account.Name).
		SetEmail(in.Account.Email).
		SetDisabled(in.Account.Disabled).
		SetAdmin(in.Account.Admin).
		SetPasswordHash(in.Hash).
		SetPasswordScheme(in.Scheme).
		SetNeedsReset(in.NeedsReset).
		Save(ctx)
	if err != nil {
		return iam.Account{}, err
	}
	current := credentialsValue(row)
	w.original = &current
	return accountValue(row), nil
}

package data

import (
	"context"
	"errors"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/session"
	"poncis/backend/internal/data/ent/user"
	"poncis/backend/internal/data/postgres"
)

type IdentityRepository struct{ db *pgxpool.Pool }
type accountWriter struct{ tx pgx.Tx }

var _ iam.IdentityRepository = (*IdentityRepository)(nil)
var _ iam.AccountWriter = (*accountWriter)(nil)

func NewIdentityRepository(db *pgxpool.Pool) (*IdentityRepository, error) {
	if db == nil {
		return nil, errors.New("identity repository requires a database pool")
	}
	return &IdentityRepository{db: db}, nil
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
		return iam.Credentials{}, storageError(err)
	}
	return credentialsValue(row), nil
}

// IssueSession locks the account, verifies the credentials are unchanged, clears the sessions that
// have expired by the database clock and stores the new one. All of it is one real transaction.
func (r *IdentityRepository) IssueSession(ctx context.Context, expected iam.Credentials, in iam.Session) (iam.Account, error) {
	var account iam.Account
	err := postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		client := postgres.ORM(tx)
		row, err := client.User.Query().Where(user.IDEQ(expected.Account.ID)).ForUpdate().Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				// The account disappeared while the password was being compared: that is a failed
				// login, not a missing resource.
				return &biz.Error{Code: biz.CodeUnauthorized, Message: "Invalid email or password"}
			}
			return err
		}
		current := credentialsValue(row)
		// A password change that happened while the password was being compared must not receive a
		// session, so the snapshot is verified against the locked row.
		if !current.Usable() || current.Hash != expected.Hash || current.Scheme != expected.Scheme {
			return &biz.Error{Code: biz.CodeUnauthorized, Message: "Invalid email or password"}
		}
		if _, err = postgres.EntExec(ctx, tx, entsql.Dialect(dialect.Postgres).
			Delete(session.Table).
			Where(entsql.And(
				entsql.EQ(session.FieldUserID, current.Account.ID),
				entsql.P(func(b *entsql.Builder) {
					b.Ident(session.FieldExpiresAt).WriteString(" <= now()")
				}),
			))); err != nil {
			return err
		}
		if err = client.Session.Create().
			SetTokenHash(in.Hash).
			SetUserID(current.Account.ID).
			SetExpiresAt(in.ExpiresAt).
			Exec(ctx); err != nil {
			return err
		}
		account = current.Account
		return nil
	})
	if err != nil {
		return iam.Account{}, storageError(err)
	}
	return account, nil
}

// Authenticate resolves one session digest to its usable account in a single joined query. No
// permission is read here: authorization happens once at the HTTP entry.
func (r *IdentityRepository) Authenticate(ctx context.Context, digest []byte) (iam.Account, error) {
	query := postgres.EntSelect(user.Table, user.FieldID, user.FieldName, user.FieldEmail, user.FieldDisabled, user.FieldAdmin, user.FieldIsPlaceholder)
	// The unique token digest resolves the session, and the database clock decides its lifetime.
	joined := entsql.Table(session.Table)
	columns := []string{user.FieldID, user.FieldName, user.FieldEmail, user.FieldDisabled, user.FieldAdmin, user.FieldIsPlaceholder}
	for i, name := range columns {
		columns[i] = query.C(name)
	}
	query.Select(columns...)
	query.Join(joined)
	query.On(joined.C(session.FieldUserID), query.C(user.FieldID))
	query.Where(entsql.EQ(joined.C(session.FieldTokenHash), digest))
	query.Where(entsql.ExprP(joined.C(session.FieldExpiresAt) + " > now()"))
	// An unusable account cannot act on a live session; the scheme rule matches Credentials.Usable.
	query.Where(entsql.And(
		entsql.EQ(user.FieldDisabled, false),
		entsql.EQ(user.FieldIsPlaceholder, false),
		entsql.EQ(user.FieldNeedsReset, false),
		entsql.EQ(user.FieldPasswordScheme, iam.PasswordPBKDF2SHA256),
	))
	account, err := postgres.EntOne[iam.Account](ctx, r.db, query)
	if err != nil {
		if postgres.NoRows(err) {
			// An ended, expired or unusable session is not a missing resource.
			return iam.Account{}, &biz.Error{Code: biz.CodeUnauthorized, Message: "Session expired or invalid"}
		}
		return iam.Account{}, storageError(err)
	}
	return account, nil
}

// EndSession removes one session; ending a session twice stays a success.
func (r *IdentityRepository) EndSession(ctx context.Context, digest []byte) error {
	_, err := postgres.ORM(r.db).Session.Delete().Where(session.TokenHash(digest)).Exec(ctx)
	return storageError(err)
}

// CreateAccount stores a new account; the database owns the scheme, reset flag, placeholder flag
// and creation time, and a taken address is a conflict.
func (r *IdentityRepository) CreateAccount(ctx context.Context, in iam.NewAccount) (iam.Account, error) {
	client := postgres.ORM(r.db)
	row, err := client.User.Create().
		SetName(in.Name).
		SetEmail(strings.ToLower(in.Email)).
		SetPasswordHash(in.PasswordHash).
		SetAdmin(in.Admin).
		Save(ctx)
	if err != nil {
		return iam.Account{}, storageError(err)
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
		return nil, storageError(err)
	}
	values := make([]iam.Account, 0, len(rows))
	for _, row := range rows {
		values = append(values, accountValue(row))
	}
	return values, nil
}

// Within binds one account command to a real transaction and classifies its failure once.
func (r *IdentityRepository) Within(ctx context.Context, command func(iam.AccountWriter) error) error {
	return storageError(postgres.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return command(&accountWriter{tx: tx})
	}))
}

// Account locks one required account; a missing one is not found.
func (w *accountWriter) Account(ctx context.Context, id int64) (iam.Credentials, error) {
	row, err := postgres.ORM(w.tx).User.Query().Where(user.IDEQ(id)).ForUpdate().Only(ctx)
	if err != nil {
		return iam.Credentials{}, err
	}
	return credentialsValue(row), nil
}

// StoreAccount writes the account fields a person may change, plus the credential columns a
// password change replaces. The account is already locked by Account in this same transaction.
// app.revoke_account_sessions compares credentials, login eligibility and administrator status
// with IS DISTINCT FROM; assigning unchanged values keeps the account's sessions.
func (w *accountWriter) StoreAccount(ctx context.Context, in iam.Credentials) (iam.Account, error) {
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
	return accountValue(row), nil
}

package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/data/ent/operationrequest"
)

// Operation serializes an idempotent API request and freezes its result, including an empty
// batch. The composite key has no entity identity, so its row is projected and inserted through
// builders. A reused key with different input is refused, never replayed.
func Operation(ctx context.Context, tx Tx, projectID int64, userID int64, kind string, key string, input any, run func() (json.RawMessage, error)) (json.RawMessage, error) {
	if key == "" || len(key) > 200 {
		return nil, ErrInvalid("Idempotency-Key required (maximum 200 bytes)")
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	digest := hex.EncodeToString(hash[:])
	if err = AdvisoryLock(ctx, tx, strconv.FormatInt(projectID, 10)+":"+strconv.FormatInt(userID, 10)+":"+kind+":"+key); err != nil {
		return nil, err
	}
	var oldHash string
	var result json.RawMessage
	existing := EntSelect(operationrequest.Table, operationrequest.FieldInputHash, operationrequest.FieldResultJSON)
	operationrequest.And(
		operationrequest.ProjectIDEQ(projectID),
		operationrequest.UserIDEQ(userID),
		operationrequest.KindEQ(kind),
		operationrequest.RequestKeyEQ(key),
	)(existing)
	err = EntScan(ctx, tx, existing, &oldHash, &result)
	if err == nil {
		if oldHash != digest {
			return nil, &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonRequestKeyReused, Message: "Idempotency key reused with different request"}
		}
		return result, nil
	}
	if !NoRows(err) {
		return nil, err
	}
	result, err = run()
	if err != nil {
		return nil, err
	}
	insert := entsql.Dialect(dialect.Postgres).Insert(operationrequest.Table).
		Columns(
			operationrequest.FieldProjectID, operationrequest.FieldUserID, operationrequest.FieldKind,
			operationrequest.FieldRequestKey, operationrequest.FieldInputHash, operationrequest.FieldResultJSON,
		)
	insert.Values(projectID, userID, kind, key, digest, result)
	_, err = EntExec(ctx, tx, insert)
	return result, err
}

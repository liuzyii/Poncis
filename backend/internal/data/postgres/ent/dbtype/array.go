package dbtype

import (
	"database/sql/driver"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
)

// StringArray preserves PostgreSQL text[] storage, rather than JSON encoding it.
type StringArray []string

func (a StringArray) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b, err := pgtype.NewMap().Encode(pgtype.TextArrayOID, pgtype.TextFormatCode, []string(a), nil)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}
func (a *StringArray) Scan(value any) error {
	switch v := value.(type) {
	case nil:
		*a = nil
		return nil
	case []string:
		*a = slices.Clone(v)
		return nil
	case string:
		return pgtype.NewMap().Scan(pgtype.TextArrayOID, pgtype.TextFormatCode, []byte(v), (*[]string)(a))
	case []byte:
		format := int16(pgtype.TextFormatCode)
		// pgx passes binary arrays through sql.Scanner as []byte. Its dimension
		// header starts with NUL; textual arrays start with '{' or '['.
		if len(v) > 0 && v[0] == 0 {
			format = pgtype.BinaryFormatCode
		}
		return pgtype.NewMap().Scan(pgtype.TextArrayOID, format, v, (*[]string)(a))
	default:
		return fmt.Errorf("text[]: unsupported scan type %T", value)
	}
}

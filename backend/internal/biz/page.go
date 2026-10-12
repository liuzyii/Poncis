package biz

// Page describes a bounded query; HTTP publishes the returned cursor separately.
type Page struct {
	After int64
	Limit int
}
type PageResult[T any] struct {
	Items      []T
	NextCursor int64
}

func (p Page) Validate() error {
	if p.After < 0 {
		return &Error{Code: CodeInvalid, Message: "Invalid cursor"}
	}
	if p.Limit < 1 || p.Limit > 500 {
		return &Error{Code: CodeInvalid, Message: "limit must be between 1 and 500"}
	}
	return nil
}

// FinishPage retains a candidate cursor before any visibility filtering by the caller.
func FinishPage[T any](items []T, page Page, id func(T) int64) PageResult[T] {
	result := PageResult[T]{Items: items}
	if len(items) > page.Limit {
		result.Items = items[:page.Limit]
		result.NextCursor = id(result.Items[len(result.Items)-1])
	}
	if result.Items == nil {
		result.Items = []T{}
	}
	return result
}

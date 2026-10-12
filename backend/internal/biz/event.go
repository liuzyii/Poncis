package biz

// Event is a committed project invalidation, shared by notification adapters and HTTP delivery.
type Event struct {
	ProjectID int64  `json:"project_id,string"`
	ObjectID  int64  `json:"object_id,omitempty,string"`
	Kind      string `json:"kind"`
}

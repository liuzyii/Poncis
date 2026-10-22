package api

import (
	"time"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/editing"
	"poncis/backend/internal/biz/iam"
)

func (a *API) registerComments(g *gin.RouterGroup) {
	g.GET("/sources/:id/comments", a.respond(200, a.requirePermission(iam.ResourceSource, iam.ReadPage), a.listSourceComments))
	g.POST("/sources/:id/comments", a.respond(201, a.requirePermission(iam.ResourceSource, iam.EditCommentOwn), a.addSourceComment))
	g.PATCH("/comments/:id", a.respond(200, a.authorizeComment, a.editSourceComment))
	g.DELETE("/comments/:id", a.respond(204, a.authorizeComment, a.editSourceComment))
}

type commentResponse struct {
	ID        int64     `json:"id,string"`
	SourceID  int64     `json:"source_id,string"`
	Content   string    `json:"content"`
	UserID    *int64    `json:"user_id,string"`
	CreatedAt time.Time `json:"created_at"`
	Version   int64     `json:"version"`
}

// commentDTO publishes the seven public note fields; the chapter is not repeated here.
func commentDTO(value editing.Comment) commentResponse {
	return commentResponse{
		ID:        value.ID,
		SourceID:  value.SourceID,
		Content:   value.Content,
		UserID:    value.UserID,
		CreatedAt: value.CreatedAt,
		Version:   value.Version,
	}
}

// listSourceComments publishes the notes of one original line.
func (a *API) listSourceComments(c *gin.Context) (any, error) {
	values, err := a.Editing.Comments(c.Request.Context(), requestID(c.Param("id")))
	if err != nil {
		return nil, err
	}
	return mapItems(values, commentDTO), nil
}

// addSourceComment writes one note on an original line; the author is the session account.
func (a *API) addSourceComment(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Content string `json:"content"`
	}](c)
	if err != nil {
		return nil, err
	}
	comment, err := a.Editing.AddComment(c.Request.Context(), serverActor(c), editing.CommentDraft{
		SourceID: requestID(c.Param("id")),
		Content:  in.Content,
	})
	if err != nil {
		return nil, err
	}
	return commentDTO(comment), nil
}

// editSourceComment consumes the comment the entry already read: PATCH rewrites the content and
// DELETE removes the note, which answers with an empty body.
func (a *API) editSourceComment(c *gin.Context) (any, error) {
	in, err := decode[struct {
		Content         string `json:"content"`
		ExpectedVersion *int64 `json:"expected_version"`
	}](c)
	if err != nil {
		return nil, err
	}
	expected, err := requiredVersion(in.ExpectedVersion, false)
	if err != nil {
		return nil, err
	}
	known := c.MustGet("documentComment").(editing.Comment)
	remove := c.Request.Method == "DELETE"
	comment, err := a.Editing.EditComment(c.Request.Context(), serverActor(c), known, editing.CommentEdit{
		ID:              requestID(c.Param("id")),
		Content:         in.Content,
		ExpectedVersion: expected,
		Remove:          remove,
	})
	if err != nil {
		return nil, err
	}
	if remove {
		return nil, nil
	}
	return commentDTO(comment), nil
}

// authorizeComment chooses the capability from the stored comment's owner.
func (a *API) authorizeComment(c *gin.Context) error {
	ctx := c.Request.Context()
	actor := serverActor(c)
	known, err := a.Editing.Comment(ctx, requestID(c.Param("id")))
	if err != nil {
		return err
	}
	permission := iam.EditCommentOthers
	if known.UserID != nil && *known.UserID == actor.ID {
		permission = iam.EditCommentOwn
	}
	scope, err := a.Access.Resolve(ctx, iam.Resource{Kind: iam.ResourceSource, ID: known.SourceID})
	if err != nil {
		return err
	}
	if err = a.Access.Authorize(ctx, actor, scope, permission); err != nil {
		return err
	}
	c.Set("documentComment", known)
	return nil
}

package data

import (
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"poncis/backend/internal/biz"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/postgres"
)

// storageError is the one persistence-to-business error conversion boundary.
func storageError(err error) error {
	if err == nil {
		return nil
	}
	var business *biz.Error
	if errors.As(err, &business) {
		return err
	}
	if postgres.NoRows(err) || entmodel.IsNotFound(err) {
		return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found", Cause: err}
	}
	var constraint *pgconn.PgError
	if errors.As(err, &constraint) && constraint.Code == "23505" {
		switch constraint.ConstraintName {
		case "files_live_name":
			return &biz.Error{Code: biz.CodeConflict, Message: "项目中已存在相同真实文件名的页面。本次上传、更换图片或切换版本未生效；请使用不同的本地文件名上传，或先更换、删除重名页面后重试。修改显示名称不会改变真实文件名。", Cause: err}
		case "export_tasks_active_format":
			return &biz.Error{Code: biz.CodeConflict, Message: "当前项目已有相同格式的导出任务正在排队或执行，请等待任务完成或取消后再创建。", Cause: err}
		}
	}
	// Storage failures are classified once, by the storage layer itself.
	if kind, known := postgres.Classify(err); known {
		switch kind {
		case postgres.KindConflict:
			return &biz.Error{Code: biz.CodeConflict, Message: "Concurrent change or duplicate resource", Cause: err}
		case postgres.KindInvalid:
			return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid relationship or field value", Cause: err}
		}
	}
	// Unknown failures keep their cause so the HTTP layer can hide the detail and log it.
	return err
}

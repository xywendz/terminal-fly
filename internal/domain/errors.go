package domain

import (
	"errors"
	"fmt"
)

// Code 是稳定的错误码，前端据此做分支处理而不必匹配文案。
type Code string

const (
	CodeInvalid     Code = "invalid_argument"
	CodeNotFound    Code = "not_found"
	CodeConflict    Code = "conflict"
	CodeAuth        Code = "auth_failed"
	CodeHostKey     Code = "host_key_changed"
	CodeNetwork     Code = "network"
	CodeForbidden   Code = "forbidden"
	CodeRateLimited Code = "rate_limited"
	CodeInternal    Code = "internal"
	CodeCanceled    Code = "canceled"
)

// Error 是带错误码的业务错误。
type Error struct {
	Code Code
	Msg  string
	Err  error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Err)
	}
	return e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// NewError 构造业务错误。
func NewError(code Code, msg string, err error) *Error {
	return &Error{Code: code, Msg: msg, Err: err}
}

// Errorf 构造带格式化消息的业务错误。
func Errorf(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// CodeOf 提取错误码，非业务错误统一归为 internal。
func CodeOf(err error) Code {
	var de *Error
	if errors.As(err, &de) {
		return de.Code
	}
	return CodeInternal
}

// MessageOf 返回面向用户的可读消息。
func MessageOf(err error) string {
	if err == nil {
		return ""
	}
	var de *Error
	if errors.As(err, &de) {
		return de.Msg
	}
	return err.Error()
}

// 常用哨兵错误。
var (
	ErrNotFound  = NewError(CodeNotFound, "对象不存在", nil)
	ErrForbidden = NewError(CodeForbidden, "操作不被允许", nil)
	ErrCanceled  = NewError(CodeCanceled, "操作已取消", nil)
)

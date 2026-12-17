package response

import (
	"errors"
	"net/http"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/gin-gonic/gin"
)

// Success  response
func Success[T any](c *gin.Context, data T) {
	r := res.Result[T]{}
	r.Msg = xerror.Success.Msg
	r.Code = xerror.Success.Code
	r.Data = data
	c.JSON(http.StatusOK, r)
}

// Error response
func Error(c *gin.Context, err error) {
	r := res.Result[any]{}
	var (
		e *xerror.Error
	)
	if errors.As(err, &e) {
		r.Msg = e.Msg
		r.Code = e.Code
	} else {
		r.Msg = xerror.InternalServerError.Msg
		r.Code = xerror.InternalServerError.Code
	}
	r.Data = map[string]any{}
	c.JSON(http.StatusOK, r)
}

// ErrorWithData response
func ErrorWithData(c *gin.Context, code int, msg string, data any) {
	r := res.Result[any]{}
	r.Code = code
	r.Msg = msg
	r.Data = data
	c.JSON(http.StatusOK, r)
}

func GetVerifiedUsersSuccess[T any](c *gin.Context, data T) {
	c.JSON(http.StatusOK, data)
}

func GetVerifiedUsersError(c *gin.Context, err error) {
	c.JSON(http.StatusOK, []struct{}{}) // return an empty array
}

// SelectSuccess  response
func SelectSuccess[T any](c *gin.Context, data T, count int) {
	r := res.PageResult[T]{}
	r.Msg = xerror.Success.Msg
	r.Code = xerror.Success.Code
	r.Data = data
	r.Total = count
	c.JSON(http.StatusOK, r)
}

// BuildVersionMismatchResponseData builds the data of a version mismatch response, with groupId attached
func BuildVersionMismatchResponseData(groupID string, mismatch map[string]int64) map[string]interface{} {
	data := make(map[string]interface{}, len(mismatch)+1)
	data["groupId"] = groupID
	for k, v := range mismatch {
		data[k] = v
	}
	return data
}

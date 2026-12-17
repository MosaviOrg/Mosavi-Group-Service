package res

type Result[T any] struct {
	// Code response code
	Code int `json:"code" validate:"required"`
	// Msg response msg
	Msg string `json:"msg" validate:"required" example:"success"`
	// Data response payload
	Data T `json:"data"`
}

type ListResult[T any] struct {
	Result[T]
	Size int `json:"size"`
}

type PageResult[T any] struct {
	Result[T]
	Total int `json:"total"`
}

type ResultSuccess struct {
	// Code response code
	Code int `json:"code"`
	// Msg response msg
	Msg string `json:"msg" example:"success"`
	// Data response payload
	Data string `json:"data"`
}

type TimeStampResp struct {
	Code int               `json:"code" validate:"required"`
	Msg  string            `json:"msg" validate:"required"`
	Data TimeStampRespData `json:"data" validate:"required"`
}
type TimeStampRespData struct {
	Timestamp int64 `json:"timestamp" validate:"required"`
}

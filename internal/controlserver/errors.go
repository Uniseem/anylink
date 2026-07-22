package controlserver

import (
	"encoding/json"
	"net/http"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

type apiError struct {
	Code             string `json:"code"`
	Message          string `json:"message"`
	DeveloperMessage string `json:"developer_message,omitempty"`
	OperationID      string `json:"operation_id,omitempty"`
	Details          any    `json:"details,omitempty"`
	HTTPStatus       int    `json:"-"`
}

func writeAPIError(w http.ResponseWriter, err apiError) {
	if err.HTTPStatus == 0 {
		err.HTTPStatus = http.StatusBadRequest
	}
	if err.Message == "" {
		err.Message = err.Code
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(err.HTTPStatus)
	_ = json.NewEncoder(w).Encode(err)
}

func errNotFound(msg string) apiError {
	return apiError{Code: apperror.NodeNotFound, Message: msg, HTTPStatus: http.StatusNotFound}
}

func errBadRequest(code, msg string) apiError {
	return apiError{Code: code, Message: msg, HTTPStatus: http.StatusBadRequest}
}

func errConflict(code, msg string) apiError {
	return apiError{Code: code, Message: msg, HTTPStatus: http.StatusConflict}
}

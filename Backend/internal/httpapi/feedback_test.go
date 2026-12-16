package httpapi

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"openqz/domain"
	"openqz/internal/master"
)

func TestTaskFeedbackKeepsOriginalRecords(t *testing.T) {
	const raw = "节点操作未完成（insufficient cpu capacity: allocated=175 requested=4 limit=177）"
	task := master.Task{ID: "3570", State: "failed", Message: raw, Action: "create"}
	for _, value := range []any{task, []master.Task{task}, []master.NetworkRuleReapplyResult{{Task: &task, Error: "connection refused"}}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		writeBusinessJSON(c, 200, value)
		body := w.Body.String()
		for _, part := range []string{`"id":3570`, `"state":"failed"`, `"action":"create"`, "还差 2 核"} {
			if !strings.Contains(body, part) || strings.Contains(body, "insufficient") || strings.Contains(body, "connection refused") || task.Message != raw {
				t.Fatal(body)
			}
		}
	}
}

func TestChineseErrorsPreserveHTTPStatus(t *testing.T) {
	for _, tt := range []struct {
		err  error
		code int
		want string
	}{
		{domain.InvalidNumber("cpu", 1, 256, true), 400, "CPU 核数"},
		{domain.ErrForbidden, 403, "权限"},
		{domain.ErrNodeState, 409, "云主机状态"},
		{errors.New("internal query details"), 500, domain.ErrService.Error()},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		writeError(c, tt.err)
		var data map[string]string
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || w.Code != tt.code || !strings.Contains(data["error"], tt.want) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

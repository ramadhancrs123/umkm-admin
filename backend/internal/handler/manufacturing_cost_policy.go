package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/neuralforgeio/internal/middleware"
)

// Cost fields are removed recursively unless sales.view_cost is effective for
// the actor in the requested outlet. json.Number preserves integer precision.
func manufacturingOKWithCostPolicy(w http.ResponseWriter, r *http.Request, scope *manufacturingContext, data interface{}) {
	manufacturingWriteWithCostPolicy(w, r, scope, data, false)
}

func manufacturingCreatedWithCostPolicy(w http.ResponseWriter, r *http.Request, scope *manufacturingContext, data interface{}) {
	manufacturingWriteWithCostPolicy(w, r, scope, data, true)
}

func manufacturingWriteWithCostPolicy(w http.ResponseWriter, r *http.Request, scope *manufacturingContext, data interface{}, created bool) {
	user := middleware.User(r)
	if user == nil || scope == nil {
		Err(w, http.StatusUnauthorized, "Tidak terautentikasi")
		return
	}

	canViewCost := canViewManufacturingCost(user.Role)
	if !canViewCost {
		allowed, err := userHasBusinessPermission(r.Context(), user.UserID, user.Role, scope.OutletID, "sales.view_cost")
		if err != nil {
			Err(w, http.StatusInternalServerError, "Gagal memverifikasi izin melihat HPP")
			return
		}
		canViewCost = allowed
	}

	if !canViewCost {
		var err error
		data, err = redactManufacturingCostFields(data)
		if err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyiapkan respons produksi")
			return
		}
	}

	if created {
		Created(w, data)
		return
	}
	OK(w, data)
}

func redactManufacturingCostFields(data interface{}) (interface{}, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var decoded interface{}
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	redactManufacturingCostValue(decoded)
	return decoded, nil
}

func redactManufacturingCostValue(value interface{}) {
	switch typed := value.(type) {
	case map[string]interface{}:
		for key, child := range typed {
			if isManufacturingCostField(key) {
				delete(typed, key)
				continue
			}
			redactManufacturingCostValue(child)
		}
	case []interface{}:
		for _, child := range typed {
			redactManufacturingCostValue(child)
		}
	}
}

func isManufacturingCostField(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	return strings.Contains(normalized, "cost") ||
		strings.Contains(normalized, "hpp") ||
		strings.Contains(normalized, "margin")
}

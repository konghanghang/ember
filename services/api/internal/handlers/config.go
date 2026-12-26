package handlers

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/middleware"
)

type configService interface {
	List() ([]configpkg.ConfigItem, error)
	Update(ctx context.Context, key string, req configpkg.UpdateConfigRequest, updatedByUserID string) (*configpkg.ConfigItem, error)
	TestGroup(group string) (*configpkg.ConfigGroupTestResult, error)
}

type ConfigHandler struct {
	service configService
}

func NewConfigHandler() *ConfigHandler {
	return &ConfigHandler{
		service: configpkg.NewConfigService(),
	}
}

func (h *ConfigHandler) GetConfigs(c *gin.Context) {
	items, err := h.service.List()
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	if c.GetString("authType") != "jwt" {
		items = slices.DeleteFunc(items, func(item configpkg.ConfigItem) bool {
			return configpkg.IsSubmissionSetting(item.Key)
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

func (h *ConfigHandler) UpdateConfig(c *gin.Context) {
	key := c.Param("key")
	if configpkg.IsSubmissionSetting(key) {
		middleware.AdminSessionOnly(c)
		if c.IsAborted() {
			return
		}
	}

	var req configpkg.UpdateConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	userID, _ := c.Get("userID")
	updatedByUserID, _ := userID.(string)

	item, err := h.service.Update(c.Request.Context(), key, req, updatedByUserID)
	if err != nil {
		switch {
		case errors.Is(err, configpkg.ErrConfigNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, configpkg.ErrConfigValidation),
			errors.Is(err, configpkg.ErrConfigNotEditable),
			errors.Is(err, configpkg.ErrConfigValueRequired),
			errors.Is(err, configpkg.ErrConfigEncryptionKeyMissing),
			errors.Is(err, configpkg.ErrPaymentMethodSettingInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, item)
}

func (h *ConfigHandler) TestConfigGroup(c *gin.Context) {
	group := c.Param("group")

	result, err := h.service.TestGroup(group)
	if err != nil {
		switch {
		case errors.Is(err, configpkg.ErrConfigGroupUnsupported):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, result)
}

package handlers

import (
	"github.com/gin-gonic/gin"
	rp "github.com/konghang/ember/backend/internal/services/resourcepoints"
)

func (h *ResourceSubmissionHandler) MyHiddenLibraries(c *gin.Context) {
	v, err := h.Service.MyLibraries(c.Request.Context(), c.GetString("userID"))
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) RedeemHiddenLibrary(c *gin.Context) {
	var req rp.RedeemInput
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Redeem(c.Request.Context(), c.GetString("userID"), c.Param("libraryId"), req)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) HiddenLibraries(c *gin.Context) {
	v, err := h.Service.AdminLibraries(c.Request.Context())
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) CreateHiddenLibrary(c *gin.Context) {
	h.SaveHiddenLibrary(c)
}

func (h *ResourceSubmissionHandler) SaveHiddenLibrary(c *gin.Context) {
	var req rp.LibraryInput
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.SaveLibrary(c.Request.Context(), c.Param("libraryId"), req)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) HiddenLibraryGrants(c *gin.Context) {
	var q rp.GrantQuery
	if c.ShouldBindQuery(&q) != nil {
		submissionResponse(c, nil, rp.ErrInvalid)
		return
	}
	v, err := h.Service.Grants(c.Request.Context(), q)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) RevokeHiddenLibraryGrant(c *gin.Context) {
	var req struct {
		Version int64  `json:"version"`
		Reason  string `json:"reason"`
	}
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Revoke(c.Request.Context(), c.Param("id"), req.Version, req.Reason)
	submissionResponse(c, v, err)
}

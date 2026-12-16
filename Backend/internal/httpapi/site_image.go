package httpapi

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

const maxSiteImageBytes = 5 << 20

var siteImageName = regexp.MustCompile(`^[a-f0-9]{64}\.(png|jpg|gif|webp)$`)
var siteImageTypes = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

func (s *Server) uploadSiteImage(c *gin.Context) {
	file, _, err := c.Request.FormFile("image")
	if err != nil {
		apiFailure(c, http.StatusBadRequest, "IMAGE_REQUIRED", "请选择图片文件")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSiteImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxSiteImageBytes {
		apiFailure(c, http.StatusBadRequest, "IMAGE_TOO_LARGE", "图片大小须在 5 MB 以内")
		return
	}
	extension, valid := siteImageTypes[http.DetectContentType(data)]
	if !valid {
		apiFailure(c, http.StatusBadRequest, "INVALID_IMAGE_TYPE", "请选择 PNG、JPEG、GIF 或 WebP 图片")
		return
	}
	name := fmt.Sprintf("%x.%s", sha256.Sum256(data), extension)
	if err := os.MkdirAll(s.config.SiteImageDir, 0750); err != nil {
		writeError(c, err)
		return
	}
	path := filepath.Join(s.config.SiteImageDir, name)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		temp, err := os.CreateTemp(s.config.SiteImageDir, ".upload-*")
		if err != nil {
			writeError(c, err)
			return
		}
		defer os.Remove(temp.Name())
		_, err = temp.Write(data)
		if closeErr := temp.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(temp.Name(), path)
			if err != nil {
				if _, statErr := os.Stat(path); statErr == nil {
					err = nil
				}
			}
		}
		if err != nil {
			writeError(c, err)
			return
		}
	} else if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"url": "/api/v1/site-images/" + name})
}

func (s *Server) siteImage(c *gin.Context) {
	name := c.Param("name")
	if !siteImageName.MatchString(name) {
		c.Status(http.StatusNotFound)
		return
	}
	for contentType, extension := range siteImageTypes {
		if strings.HasSuffix(name, "."+extension) {
			c.Header("Content-Type", contentType)
			break
		}
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.File(filepath.Join(s.config.SiteImageDir, name))
}

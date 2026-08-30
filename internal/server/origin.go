package server

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/weborigin"
)

func NewOriginPolicy(c *conf.Server) (*weborigin.Policy, error) {
	return weborigin.New(c)
}

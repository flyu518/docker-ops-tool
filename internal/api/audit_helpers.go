package api

import (
	"docker-ops-tool/internal/database"

	"github.com/gin-gonic/gin"
)

func databaseListOptions(c *gin.Context) (database.ListOptions, bool) {
	projectID, ok := queryUint(c, "projectId")
	if !ok {
		return database.ListOptions{}, false
	}
	page, size, ok := pageOptions(c, 20)
	if !ok {
		return database.ListOptions{}, false
	}
	return database.ListOptions{
		Page: page, PageSize: size,
		Query: c.Query("q"), Action: c.Query("action"), Result: c.Query("result"), Project: projectID,
	}, true
}

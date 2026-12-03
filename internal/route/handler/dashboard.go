package handler

import (
	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/dashboard"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/route/response"
	"github.com/gin-gonic/gin"
)

type DashboardController struct {
	service dashboard.Service
}

func NewDashboardController(service dashboard.Service) *DashboardController {
	return &DashboardController{service: service}
}

// DashboardSummary
// @Summary Dashboard summary
// @Description Users by status, money held and pending deposit and withdraw requests per currency, and today's activity (UTC). Admin accounts aren't counted as users.
// @Tags Admin
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpDashboardSummaryResp "Response"
// @Security BearerAuth
// @Router /admin/v1/dashboard/summary [get]
func (d *DashboardController) DashboardSummary(c *gin.Context) {
	s, err := d.service.Summary(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, types.HttpDashboardSummaryResp{HttpRespBase: response.Ok(c), Data: types.HttpDashboardSummary{
		Users: types.HttpDashboardUsers{
			Total: s.Users.Total, Initialized: s.Users.Initialized, Activated: s.Users.Activated, Blocked: s.Users.Blocked,
		},
		Balances:         currencyTotals(s.Balances),
		PendingDeposits:  currencyTotals(s.PendingDeposits),
		PendingWithdraws: currencyTotals(s.PendingWithdraws),
		Today:            dashboardDay(s.Today),
	}})
}

// DashboardActivity
// @Summary Dashboard activity
// @Description New users and money moved per UTC day, oldest first, today (so far) last. Days without activity are included.
// @Tags Admin
// @version 1.0
// @Param days query int false "number of days, 1-90 (default 7)"
// @produce json
// @Success 200 {object} types.HttpDashboardActivityResp "Response"
// @failure 400 {object} types.HttpRespError "invalid query"
// @Security BearerAuth
// @Router /admin/v1/dashboard/activity [get]
func (d *DashboardController) DashboardActivity(c *gin.Context) {
	var q types.HttpDashboardActivityQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	days, err := d.service.Activity(c.Request.Context(), q.Days)
	if err != nil {
		response.Error(c, err)
		return
	}
	data := make([]types.HttpDashboardDay, len(days))
	for i, day := range days {
		data[i] = dashboardDay(day)
	}
	response.JSON(c, types.HttpDashboardActivityResp{HttpRespBase: response.Ok(c), Data: data})
}

func dashboardDay(d dashboard.Day) types.HttpDashboardDay {
	return types.HttpDashboardDay{
		Date: d.Date, NewUsers: d.NewUsers,
		Deposits: currencyTotals(d.Deposits), Withdraws: currencyTotals(d.Withdraws), Transfers: currencyTotals(d.Transfers),
	}
}

func currencyTotals(in []models.CurrencyTotal) []types.HttpCurrencyTotal {
	out := make([]types.HttpCurrencyTotal, len(in))
	for i, t := range in {
		out[i] = types.HttpCurrencyTotal{Currency: t.Currency, Count: t.Count, Amount: t.Amount.String()}
	}
	return out
}

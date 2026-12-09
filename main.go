// forecast-mcp lets an AI assistant ask the medicine demand forecasting app what to order.
// It is an MCP server over stdio and only reads the app's public, aggregated endpoints.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultAPI = "https://medicine-demand-forecast.onrender.com"

type point struct {
	Month    string  `json:"month"`
	Packets  float64 `json:"packets"`
	Forecast bool    `json:"forecast"`
}

type forecastResp struct {
	Medicine string    `json:"medicine"`
	History  []point   `json:"history"`
	Forecast []point   `json:"forecast"`
	Buffer   []float64 `json:"buffer"`
	Changed  string    `json:"changed"`
}

type medicine struct {
	Name     string   `json:"name"`
	Diseases []string `json:"diseases"`
	Packets  float64  `json:"packets"`
	Records  int      `json:"records"`
}

// api is a small read-only client. The free host sleeps when idle, so the first call can take a minute.
type api struct {
	base string
	http *http.Client
}

func (a *api) get(ctx context.Context, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", a.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	res, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode != 200 {
		return fmt.Errorf("forecast app answered %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

// resolve matches a medicine name ignoring case, and lists the real names when there is no match.
func (a *api) resolve(ctx context.Context, name string) (string, error) {
	var meds []medicine
	if err := a.get(ctx, "/api/medicines", nil, &meds); err != nil {
		return "", err
	}
	names := make([]string, len(meds))
	for i, m := range meds {
		names[i] = m.Name
		if strings.EqualFold(m.Name, strings.TrimSpace(name)) {
			return m.Name, nil
		}
	}
	return "", fmt.Errorf("no medicine called %q; known medicines: %s", name, strings.Join(names, ", "))
}

func (a *api) forecast(ctx context.Context, name string, months int) (string, forecastResp, error) {
	var f forecastResp
	real, err := a.resolve(ctx, name)
	if err != nil {
		return "", f, err
	}
	err = a.get(ctx, "/api/forecast", url.Values{"medicine": {real}, "months": {fmt.Sprint(months)}}, &f)
	return real, f, err
}

func packets(ps []point) []float64 {
	out := make([]float64, len(ps))
	for i, p := range ps {
		out[i] = p.Packets
	}
	return out
}

// ---- tools ----

type noInput struct{}

type listOut struct {
	Medicines []medicine `json:"medicines"`
}

type forecastIn struct {
	Medicine string `json:"medicine" jsonschema:"medicine name, e.g. Amoxicillin (case does not matter)"`
	Months   int    `json:"months,omitempty" jsonschema:"how many months ahead, 1 to 24 (default 3)"`
}

type forecastOut struct {
	Summary       string    `json:"summary"`
	Medicine      string    `json:"medicine"`
	Forecast      []point   `json:"forecast"`
	SafetyMargins []float64 `json:"safety_margins,omitempty"`
	RecentHistory []point   `json:"recent_history"`
	Warning       string    `json:"warning,omitempty"`
}

type orderIn struct {
	Medicine      string  `json:"medicine" jsonschema:"medicine name, e.g. Amoxicillin"`
	Stock         float64 `json:"stock" jsonschema:"packets on the shelf now"`
	DeliveryWeeks float64 `json:"delivery_weeks,omitempty" jsonschema:"weeks a new order takes to arrive, 0 to 13 (default 2)"`
	CoverMonths   float64 `json:"cover_months,omitempty" jsonschema:"months of demand the order should cover once it arrives (default 1)"`
}

type orderOut struct {
	Summary      string   `json:"summary"`
	Medicine     string   `json:"medicine"`
	Order        int      `json:"order_packets"`
	Expected     float64  `json:"expected_demand_packets"`
	SafetyMargin float64  `json:"safety_margin_packets"`
	RunsOutIn    *float64 `json:"months_until_empty,omitempty"`
}

type modelOut struct {
	Summary string         `json:"summary"`
	Model   map[string]any `json:"model"`
}

func newServer(a *api) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "forecast-mcp", Version: "0.1.0"}, nil)

	mcp.AddTool(s, &mcp.Tool{Name: "list_medicines",
		Description: "List the medicines the forecasting app has records for, with total packets and record counts."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, listOut, error) {
			var meds []medicine
			err := a.get(ctx, "/api/medicines", nil, &meds)
			return nil, listOut{meds}, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "forecast_demand",
		Description: "Forecast monthly demand (in packets) for one medicine, with the safety margin to add and its last few months of real history."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in forecastIn) (*mcp.CallToolResult, forecastOut, error) {
			months := in.Months
			if months == 0 {
				months = 3
			}
			if months < 1 || months > 24 {
				return nil, forecastOut{}, fmt.Errorf("months must be 1 to 24")
			}
			name, f, err := a.forecast(ctx, in.Medicine, months)
			if err != nil {
				return nil, forecastOut{}, err
			}
			out := forecastOut{Medicine: name, Forecast: f.Forecast, SafetyMargins: f.Buffer, Warning: f.Changed}
			out.RecentHistory = f.History[max(0, len(f.History)-6):]
			var parts []string
			for _, p := range f.Forecast {
				parts = append(parts, fmt.Sprintf("%s %.0f", p.Month, p.Packets))
			}
			out.Summary = fmt.Sprintf("%s demand forecast in packets: %s.", name, strings.Join(parts, ", "))
			if len(f.Buffer) == 0 {
				out.Summary += " Too little history for a safety margin."
			}
			return nil, out, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "suggest_order",
		Description: "Say how many packets of a medicine to order now, from current stock, delivery time and how many months the order should cover. Uses the same rule as the app's Order page."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in orderIn) (*mcp.CallToolResult, orderOut, error) {
			if in.Stock < 0 {
				return nil, orderOut{}, fmt.Errorf("stock cannot be negative")
			}
			weeks, cover := in.DeliveryWeeks, in.CoverMonths
			if weeks == 0 {
				weeks = 2
			}
			if cover == 0 {
				cover = 1
			}
			if weeks < 0 || weeks > 13 || cover < 0 || cover > 6 {
				return nil, orderOut{}, fmt.Errorf("delivery_weeks must be 0 to 13 and cover_months 0 to 6")
			}
			name, f, err := a.forecast(ctx, in.Medicine, 6)
			if err != nil {
				return nil, orderOut{}, err
			}
			o := plan(in.Stock, packets(f.Forecast), f.Buffer, weeks, cover)
			out := orderOut{Medicine: name, Order: o.Order, Expected: round1(o.Expected), SafetyMargin: round1(o.Margin), RunsOutIn: o.RunsOutIn}
			out.Summary = fmt.Sprintf("Order %d packets of %s: expect %.1f packets of demand plus a %.1f packet safety margin, less %.0f in stock.",
				o.Order, name, o.Expected, o.Margin, in.Stock)
			if len(f.Buffer) == 0 {
				out.Summary += " No safety margin yet: too little history."
			}
			if o.RunsOutIn != nil {
				out.Summary += fmt.Sprintf(" Stock runs out in about %.1f months.", *o.RunsOutIn)
			}
			return nil, out, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "forecast_accuracy",
		Description: "How well the forecasting method has done on past months: which method it uses and its average miss in packets."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, modelOut, error) {
			var raw map[string]any
			if err := a.get(ctx, "/api/model", nil, &raw); err != nil {
				return nil, modelOut{}, err
			}
			var m struct {
				Chosen string             `json:"chosen"`
				MAE    map[string]float64 `json:"mae"`
				Mean   float64            `json:"mean_monthly_packets"`
			}
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &m)
			return nil, modelOut{fmt.Sprintf("The app uses %q, which missed by %.2f packets a month on average (a typical month is %.1f packets).",
				m.Chosen, m.MAE[m.Chosen], m.Mean), raw}, nil
		})
	return s
}

func round1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }

func main() {
	base := os.Getenv("FORECAST_API_URL")
	if base == "" {
		base = defaultAPI
	}
	a := &api{strings.TrimRight(base, "/"), &http.Client{Timeout: 90 * time.Second}}
	// stdout carries the protocol, so log to stderr only
	log.SetOutput(os.Stderr)
	if err := newServer(a).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}

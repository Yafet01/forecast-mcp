package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var flat = []float64{10, 10, 10, 10, 10, 10}
var margins = []float64{5, 8, 10, 12, 14, 16}

func TestPlan(t *testing.T) {
	// 2 weeks delivery + 1 month cover = 1.4615 months: 14.615 expected + 6.385 margin = 21
	if o := plan(0, flat, margins, 2, 1); o.Order != 21 {
		t.Fatalf("empty shelf: want 21, got %+v", o)
	}
	if o := plan(15, flat, margins, 2, 1); o.Order != 6 {
		t.Fatalf("15 in stock: want 6, got %+v", o)
	}
	if o := plan(100, flat, margins, 2, 1); o.Order != 0 || o.RunsOutIn != nil {
		t.Fatalf("plenty in stock: want no order and no run-out, got %+v", o)
	}
	if o := plan(25, flat, margins, 2, 1); o.RunsOutIn == nil || *o.RunsOutIn != 2.5 {
		t.Fatalf("25 in stock at 10 a month runs out in 2.5 months, got %+v", o)
	}
	// too new for a margin: order the expected demand only
	if o := plan(0, flat, nil, 0, 1); o.Order != 10 || o.Margin != 0 {
		t.Fatalf("no margin: want 10, got %+v", o)
	}
}

// fakeApp stands in for the forecasting app so the test never touches the live site.
func fakeApp() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/medicines":
			w.Write([]byte(`[{"name":"Amoxicillin","diseases":["Infection"],"packets":2595,"records":462}]`))
		case "/api/forecast":
			if r.URL.Query().Get("medicine") != "Amoxicillin" {
				http.Error(w, "no records for that medicine", 404)
				return
			}
			w.Write([]byte(`{"medicine":"Amoxicillin","history":[{"month":"2026-10","packets":9,"forecast":false}],
				"forecast":[{"month":"2026-12","packets":10,"forecast":true},{"month":"2027-01","packets":10,"forecast":true},
				{"month":"2027-02","packets":10,"forecast":true},{"month":"2027-03","packets":10,"forecast":true},
				{"month":"2027-04","packets":10,"forecast":true},{"month":"2027-05","packets":10,"forecast":true}],
				"buffer":[5,8,10,12,14,16],"changed":""}`))
		case "/api/model":
			w.Write([]byte(`{"chosen":"Two months ago","mae":{"Two months ago":6.45},"mean_monthly_packets":22.5}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func call(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (*mcp.CallToolResult, string) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return res, text.String()
}

// TestTools drives the server through a real MCP client over an in-memory connection.
func TestTools(t *testing.T) {
	app := fakeApp()
	defer app.Close()
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := newServer(&api{app.URL, app.Client()}).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	tools, err := sess.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 4 {
		t.Fatalf("want 4 tools, got %v %v", tools, err)
	}

	res, text := call(t, sess, "suggest_order", map[string]any{"medicine": "amoxicillin", "stock": 15})
	if res.IsError || !strings.Contains(text, `"order_packets":6`) {
		t.Fatalf("suggest_order (lower-case name, 15 in stock) should say 6: %v %s", res.IsError, text)
	}

	_, text = call(t, sess, "forecast_demand", map[string]any{"medicine": "Amoxicillin", "months": 2})
	var f forecastOut
	if err := json.Unmarshal([]byte(text), &f); err != nil || f.Medicine != "Amoxicillin" || !strings.Contains(f.Summary, "2026-12 10") {
		t.Fatalf("forecast_demand: %v %s", err, text)
	}

	res, text = call(t, sess, "forecast_demand", map[string]any{"medicine": "Aspirin"})
	if !res.IsError || !strings.Contains(text, "known medicines: Amoxicillin") {
		t.Fatalf("unknown medicine should be an error that lists the real ones: %v %s", res.IsError, text)
	}

	res, _ = call(t, sess, "suggest_order", map[string]any{"medicine": "Amoxicillin", "stock": -1})
	if !res.IsError {
		t.Fatal("negative stock should be rejected")
	}

	_, text = call(t, sess, "forecast_accuracy", nil)
	if !strings.Contains(text, "6.45") {
		t.Fatalf("forecast_accuracy: %s", text)
	}
}

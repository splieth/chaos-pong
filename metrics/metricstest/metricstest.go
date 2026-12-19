// Package metricstest reads metrics the way Prometheus does.
package metricstest

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Samples maps every series to its value. The keys look like in the text
// format, with the labels in alphabetical order:
//
//	chaos_pong_score{player="left"}
type Samples map[string]float64

// Scrape asks handler for its metrics.
func Scrape(t *testing.T, handler http.Handler) Samples {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	samples := Samples{}
	lines := bufio.NewScanner(recorder.Body)
	for lines.Scan() {
		line := lines.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		split := strings.LastIndex(line, " ")
		require.Positive(t, split, line)
		value, err := strconv.ParseFloat(line[split+1:], 64)
		require.NoError(t, err, line)
		samples[line[:split]] = value
	}
	require.NoError(t, lines.Err())
	return samples
}

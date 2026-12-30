package handler

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/k057ya/go-metrics/internal/repository"
	"go.uber.org/zap"
)

// ListAllMetrics отвечает на GET / страницей HTML со значениями метрик
// и ссылками на них. При ошибке чтения хранилища возвращает 500.
func ListAllMetrics(resp http.ResponseWriter, req *http.Request, storage repository.StorageLister, log *zap.SugaredLogger) {
	metrics, err := storage.List(req.Context())
	if err != nil {
		log.Errorw("error listing metrics", err)
		http.Error(resp, "cannot list metrics", http.StatusInternalServerError)
		return
	}

	resp.Header().Set("Content-Type", "text/html; charset=utf-8")
	resp.WriteHeader(http.StatusOK)

	var html strings.Builder
	html.WriteString("<h1>Metrics List</h1><ul>\n")

	if len(metrics) == 0 {
		html.WriteString("<li><em>Storage is empty.</em></li>")
	}

	for _, metric := range metrics {

		html.WriteString(fmt.Sprintf(
			`<li><a href="%s"><b>%s</b></a>: <pre>%s</pre></li>`,
			metric.URL(),
			metric.ID,
			metric.StringValue(),
		))

	}
	html.WriteString("</ul>")

	_, err = resp.Write([]byte(html.String()))
	if err != nil {
		log.Warnw("error writing response", err)
		return
	}
}

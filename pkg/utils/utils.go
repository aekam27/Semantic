// Package util holds shared HTTP helpers.
package util

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const maxResponseBytes = 32 << 20

// DecodeRequest requires exactly one JSON object and checks the entire body,
// including trailing whitespace, against the size limit.
func DecodeRequest(w http.ResponseWriter, r *http.Request, dst any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing request data")
	}
	return nil
}

func PostJSON(ctx context.Context, client *http.Client, url string, doc any, apiKey string) ([]byte, error) {
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "ApiKey "+apiKey)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("unexpected upstream status %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if len(data) > maxResponseBytes {
		return nil, errors.New("upstream response too large")
	}
	return data, err
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		format, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(format), "gzip") {
			continue
		}
		if !hasParams {
			return true
		}
		k, v, ok := strings.Cut(strings.TrimSpace(params), "=")
		q, err := strconv.ParseFloat(v, 64)
		return ok && k == "q" && err == nil && q > 0 && q <= 1
	}
	return false
}

func WriteJSON(w http.ResponseWriter, r *http.Request, data []byte) {
	w.Header().Add("Vary", "Accept-Encoding")
	w.Header().Set("Content-Type", "application/json")
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		_, _ = gz.Write(data)
		return
	}
	_, _ = w.Write(data)
}

// Package model описывает метрики, которыми обмениваются агент и сервер.
package model

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
)

const (
	// MetricsTypeCounter обозначает целочисленный счётчик, к которому прибавляют Delta.
	MetricsTypeCounter = "counter"
	// MetricsTypeGauge обозначает метрику, сохраняющую последнее значение Value.
	MetricsTypeGauge = "gauge"
)

// Metrics представляет одну метрику с именем ID и типом MType.
// Для counter поле Delta содержит приращение при записи и сумму при чтении.
// Для gauge поле Value содержит измеренное значение. Указатели позволяют
// отличить ноль от отсутствующего поля в JSON.
type Metrics struct {
	ID    string   `json:"id"`
	MType string   `json:"type"`
	Delta *int64   `json:"delta,omitempty"`
	Value *float64 `json:"value,omitempty"`
	Hash  string   `json:"hash,omitempty"`
}

// StringValue возвращает число в десятичной записи или «-», если тип
// неизвестен или соответствующее поле не задано.
func (metrics *Metrics) StringValue() string {
	switch metrics.MType {
	case MetricsTypeCounter:
		if metrics.Delta == nil {
			break
		}
		return strconv.FormatInt(*metrics.Delta, 10)
	case MetricsTypeGauge:
		if metrics.Value == nil {
			break
		}
		return strconv.FormatFloat(*metrics.Value, 'f', -1, 64)
	}
	return "-"
}

// URL возвращает относительный путь для чтения метрики методом GET.
func (metrics *Metrics) URL() string {
	return fmt.Sprintf("/value/%s/%s", url.PathEscape(metrics.MType), url.PathEscape(metrics.ID))
}

// Parse записывает v в Delta или Value в зависимости от MType.
// Для counter требуется десятичное целое int64, для gauge — конечное число float64.
func (metrics *Metrics) Parse(v string) error {
	switch metrics.MType {
	case MetricsTypeCounter:
		counterVal, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return errors.New("invalid metric value")
		}
		metrics.Delta = &counterVal
	case MetricsTypeGauge:
		gaugeVal, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsInf(gaugeVal, 0) || math.IsNaN(gaugeVal) {
			return errors.New("invalid metric value")
		}
		metrics.Value = &gaugeVal
	default:
		return errors.New("invalid metric type")
	}
	return nil
}

// ValidateValue проверяет наличие Delta для counter или Value для gauge.
func (metrics *Metrics) ValidateValue() error {
	var err error
	switch metrics.MType {
	case MetricsTypeCounter:
		if metrics.Delta == nil {
			err = errors.New("metrics delta is not set")
		}
	case MetricsTypeGauge:
		if metrics.Value == nil {
			err = errors.New("metrics value is not set")
		}
	default:
		err = errors.New("invalid metric type")
	}
	if err != nil {
		return err
	}
	return nil
}

// ValidateType проверяет, что MType равен [MetricsTypeCounter] или [MetricsTypeGauge].
func (metrics *Metrics) ValidateType() error {
	var err error
	switch metrics.MType {
	case MetricsTypeCounter:
	case MetricsTypeGauge:
	default:
		err = errors.New("invalid metric type")
	}
	if err != nil {
		return err
	}
	return nil
}

// ValidateID возвращает ошибку, если имя метрики пустое.
func (metrics *Metrics) ValidateID() error {
	if metrics.ID == "" {
		return errors.New("metric name is not specified")
	}
	return nil
}

// Validate проверяет имя, тип и наличие значения метрики перед записью.
func (metrics *Metrics) Validate() error {
	if err := metrics.ValidateID(); err != nil {
		return err
	}
	if err := metrics.ValidateType(); err != nil {
		return err
	}
	if err := metrics.ValidateValue(); err != nil {
		return err
	}

	return nil
}

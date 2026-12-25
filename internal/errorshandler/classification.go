// Package errorshandler определяет, какие сетевые ошибки и ошибки PostgreSQL
// допускают повтор операции, и управляет повторными попытками.
package errorshandler

// Classification выражает решение о повторе операции после ошибки.
type Classification int

const (
	// NotApplicable — классификатор не распознал ошибку.
	NotApplicable Classification = iota
	// NonRetriable — операцию не следует повторять.
	NonRetriable
	// Retriable — операцию можно повторить.
	Retriable
)

// Classifier определяет, можно ли повторить операцию после конкретной ошибки.
type Classifier interface {
	// Classify возвращает [NotApplicable], если классификатор не распознал ошибку.
	Classify(error) Classification
}

// BaseClassifier адаптирует функцию классификации к интерфейсу [Classifier].
type BaseClassifier struct {
	classify func(error) Classification
}

// NewBaseClassifier создаёт классификатор на основе функции classify.
func NewBaseClassifier(classify func(error) Classification) BaseClassifier {
	return BaseClassifier{classify: classify}
}

// Classify вызывает заданную функцию или возвращает [NotApplicable], если она равна nil.
func (c BaseClassifier) Classify(err error) Classification {
	if c.classify == nil {
		return NotApplicable
	}
	return c.classify(err)
}

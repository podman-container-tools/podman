package matchers

import (
	"strings"

	"github.com/onsi/gomega/format"
	"github.com/onsi/gomega/types"
)

type OrMatcher struct {
	Matchers []types.GomegaMatcher

	// state
	firstSuccessfulMatcher types.GomegaMatcher
}

func (m *OrMatcher) Match(actual any) (success bool, err error) {
	m.firstSuccessfulMatcher = nil
	for _, matcher := range m.Matchers {
		success, err := matcher.Match(actual)
		if err != nil {
			return false, err
		}
		if success {
			m.firstSuccessfulMatcher = matcher
			return true, nil
		}
	}
	return false, nil
}

func (m *OrMatcher) FailureMessage(actual any) (message string) {
	messages := make([]string, len(m.Matchers))
	for i, nested := range m.Matchers {
		messages[i] = nested.FailureMessage(actual)
	}
	return bulletedMessage(actual, "To satisfy at least one of these matchers:", messages)
}

func bulletedMessage(actual any, heading string, messages []string) string {
	expected := format.Message(actual, "")
	b := strings.Builder{}
	b.WriteString(heading)
	if len(messages) == 0 {
		b.WriteString(" []")
	}
	for _, msg := range messages {
		b.WriteString("\n- ")
		// only a message that restates the same actual is trimmed; a matcher that formats something else
		// (WithTransform's transformed value, HaveHTTPStatus's response) keeps its own header
		msg = strings.TrimPrefix(msg, expected)
		// a trailing newline (gstruct's MatchAllFields) would otherwise leave a line holding only the indent
		msg = strings.TrimSuffix(msg, "\n")
		b.WriteString(strings.ReplaceAll(msg, "\n", "\n  "))
	}
	return format.Message(actual, b.String())
}

func (m *OrMatcher) NegatedFailureMessage(actual any) (message string) {
	return m.firstSuccessfulMatcher.NegatedFailureMessage(actual)
}

func (m *OrMatcher) MatchMayChangeInTheFuture(actual any) bool {
	/*
		Example with 3 matchers: A, B, C

		Match evaluates them: F, T, <?>  => T
		So match is currently T, what should MatchMayChangeInTheFuture() return?
		Seems like it only depends on B, since currently B MUST change to allow the result to become F

		Match eval: F, F, F  => F
		So match is currently F, what should MatchMayChangeInTheFuture() return?
		Seems to depend on ANY of them being able to change to T.
	*/

	if m.firstSuccessfulMatcher != nil {
		// one of the matchers succeeded.. it must be able to change in order to affect the result
		return types.MatchMayChangeInTheFuture(m.firstSuccessfulMatcher, actual)
	} else {
		// so all matchers failed.. Any one of them changing would change the result.
		for _, matcher := range m.Matchers {
			if types.MatchMayChangeInTheFuture(matcher, actual) {
				return true
			}
		}
		return false // none of were going to change
	}
}

package decor

// Conditional if cond is true returns decorator a otherwise b.
//
//	`cond` bool
//
//	`a` Decorator
//
//	`b` Decorator
func Conditional(cond bool, a, b Decorator) Decorator {
	if cond {
		return a
	}
	return b
}

// ConditionalLazy if condition is true calls a otherwise b.
//
//	`cond` bool
//
//	`a` func() Decorator
//
//	`b` func() Decorator
func ConditionalLazy(cond bool, a, b func() Decorator) Decorator {
	switch {
	case cond && a != nil:
		return a()
	case !cond && b != nil:
		return b()
	}
	return nil
}

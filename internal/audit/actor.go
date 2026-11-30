package audit

import "context"

type actorCtxKey struct{}

// WithActor attaches the name of the person (or API key) who asked for the
// work to ctx, so code far below the HTTP handler can say who the work is for.
// The pull request list reads it: without it every tracked pull request said
// the user was "system" (LO-36). An empty name leaves ctx as it was.
func WithActor(ctx context.Context, name string) context.Context {
	if name == "" {
		return ctx
	}
	return context.WithValue(ctx, actorCtxKey{}, name)
}

// ActorFromContext returns the name set by WithActor, or "" when the work was
// not started by a known person.
func ActorFromContext(ctx context.Context) string {
	name, _ := ctx.Value(actorCtxKey{}).(string)
	return name
}

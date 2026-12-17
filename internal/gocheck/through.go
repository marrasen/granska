package gocheck

import (
	"context"
	"go/types"
	"strings"
)

// through are the other declarations a method can be called by: those of the interfaces its type fits, or for an
// interface's method, those of the types that fit it. They are looked for in some packages and all these import.
func (e *Engine) through(ctx context.Context, v *view, n name, declared Place, some []*pkg) ([]Place, error) {
	f, ok := n.what.(*types.Func)
	if !ok || f.Signature().Recv() == nil {
		return nil, nil
	}
	in := v.byFile[same(declared.File)]
	if len(in) == 0 {
		return nil, nil
	}
	home := plain(in)
	if err := e.declare(ctx, v, append([]*pkg{home}, some...)); err != nil {
		return nil, err
	}
	// The method as the other packages see it. What was read whole has types of its own, which fit nothing else.
	var own *types.Named
	for _, t := range named(home.api) {
		if m := method(t, f.Name()); m != nil && e.place(m.Pos(), len(f.Name())) == declared {
			own = t
		}
	}
	if own == nil {
		return nil, nil
	}
	var out []Place
	for _, p := range v.packages {
		if p.api == nil || strings.HasSuffix(p.ImportPath, ".test") {
			continue
		}
		for _, t := range named(p.api) {
			if types.IsInterface(t) == types.IsInterface(own) {
				continue
			}
			wide, fits := t, own
			if types.IsInterface(own) {
				wide, fits = own, t
			}
			m := method(t, f.Name())
			if m != nil && types.Implements(types.NewPointer(fits), wide.Underlying().(*types.Interface)) {
				out = append(out, e.place(m.Pos(), len(f.Name())))
			}
		}
	}
	return out, nil
}

// named are the types a package declares, those with type parameters left out.
func named(p *types.Package) (out []*types.Named) {
	for _, name := range p.Scope().Names() {
		if t, ok := p.Scope().Lookup(name).(*types.TypeName); ok && !t.IsAlias() {
			if t, ok := t.Type().(*types.Named); ok && t.TypeParams().Len() == 0 {
				out = append(out, t)
			}
		}
	}
	return out
}

// method is t's method of a name, its own or one it got from a type inside it.
func method(t *types.Named, name string) *types.Func {
	o, _, _ := types.LookupFieldOrMethod(t, true, t.Obj().Pkg(), name)
	m, _ := o.(*types.Func)
	return m
}

// declare reads the declarations of some packages and of everything they import.
func (e *Engine) declare(ctx context.Context, v *view, some []*pkg) error {
	if err := e.ready(ctx, v, some...); err != nil {
		return err
	}
	var left []*pkg // none of these imports another, or that would be read already
	for _, p := range some {
		if p.api == nil {
			p.api = types.Unsafe // taken, in case it comes twice
			left = append(left, p)
		}
	}
	got := make([]*types.Package, len(left))
	e.each(len(left), func(i int) { got[i], _, _ = e.check(v, left[i], nil, func([]byte) bool { return false }) })
	for i, p := range left {
		p.api = got[i]
	}
	return ctx.Err()
}

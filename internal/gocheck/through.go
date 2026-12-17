package gocheck

import (
	"context"
	"errors"
	"go/types"
	"iter"
	"path/filepath"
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
	for t := range fitting(v, own) {
		if m := method(t, f.Name()); m != nil {
			out = append(out, e.place(m.Pos(), len(f.Name())))
		}
	}
	return out, nil
}

// Implementations are the types that fit the interface at a place, or the interfaces that the type there fits. For a method
// they are the methods, and for a variable those of its type.
func (e *Engine) Implementations(ctx context.Context, at Place) (found []Place, missing Missing, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, err := e.at(ctx, at)
	if err != nil {
		return nil, missing, err
	}
	if v, ok := n.what.(*types.Var); ok {
		t := v.Type()
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		if t, ok := types.Unalias(t).(*types.Named); ok {
			n.what = t.Obj()
		}
	}
	f, isFunc := n.what.(*types.Func)
	if _, isType := n.what.(*types.TypeName); !isType && (!isFunc || f.Signature().Recv() == nil) {
		return nil, missing, errors.New("only types and methods have implementations")
	}
	if e.inside(at.File) {
		if err := e.all(ctx, n.v, at.File); err != nil {
			return nil, missing, err
		}
	}
	if !n.what.Pos().IsValid() {
		return nil, missing, errors.New(n.what.Name() + " is a part of Go itself")
	}
	declared := e.place(n.what.Pos(), len(n.what.Name()))
	some, missing := e.project(n.v, filepath.Dir(declared.File))
	if isFunc {
		found, err = e.through(ctx, n.v, n, declared, some)
		return inOrder(found), missing, err
	}
	in := n.v.byFile[same(declared.File)]
	if len(in) == 0 {
		return nil, missing, nil
	}
	home := plain(in)
	if err := e.declare(ctx, n.v, append([]*pkg{home}, some...)); err != nil {
		return nil, missing, err
	}
	for _, own := range named(home.api) { // the type as the other packages see it
		if e.place(own.Obj().Pos(), len(own.Obj().Name())) == declared {
			for t := range fitting(n.v, own) {
				found = append(found, e.place(t.Obj().Pos(), len(t.Obj().Name())))
			}
		}
	}
	return inOrder(found), missing, ctx.Err()
}

// fitting are the types read so far that fit an interface, or the interfaces that another type fits.
func fitting(v *view, own *types.Named) iter.Seq[*types.Named] {
	return func(yield func(*types.Named) bool) {
		for _, p := range v.packages {
			if p.api == nil || strings.HasSuffix(p.ImportPath, ".test") {
				continue
			}
			for _, t := range named(p.api) {
				wide, fits := t, own
				if types.IsInterface(own) {
					wide, fits = own, t
				}
				if types.IsInterface(t) == types.IsInterface(own) || !p.ours && !t.Obj().Exported() {
					continue
				}
				i := wide.Underlying().(*types.Interface)
				if !i.Empty() && types.Implements(types.NewPointer(fits), i) && !yield(t) {
					return
				}
			}
		}
	}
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

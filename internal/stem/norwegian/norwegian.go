//! Generated from norwegian.sbl by Snowball 3.0.0 - https://snowballstem.org/

package norwegian

import (
	snowballRuntime "github.com/rcarmo/tsuri/internal/stem/snowball"
)

var A_0 = []*snowballRuntime.Among{
	&snowballRuntime.Among{Str: "", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ind", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "kk", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "nk", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "amm", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "omm", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "kap", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "skap", A: 6, B: 1, F: nil},
	&snowballRuntime.Among{Str: "pp", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "lt", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "ast", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "øst", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "v", A: 0, B: -1, F: nil},
	&snowballRuntime.Among{Str: "hav", A: 12, B: 1, F: nil},
	&snowballRuntime.Among{Str: "giv", A: 12, B: 1, F: nil},
}

var A_1 = []*snowballRuntime.Among{
	&snowballRuntime.Among{Str: "a", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "e", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ede", A: 1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ande", A: 1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ende", A: 1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ane", A: 1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ene", A: 1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "hetene", A: 6, B: 1, F: nil},
	&snowballRuntime.Among{Str: "erte", A: 1, B: 4, F: nil},
	&snowballRuntime.Among{Str: "en", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "heten", A: 9, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ar", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "er", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "heter", A: 12, B: 1, F: nil},
	&snowballRuntime.Among{Str: "s", A: -1, B: 3, F: nil},
	&snowballRuntime.Among{Str: "as", A: 14, B: 1, F: nil},
	&snowballRuntime.Among{Str: "es", A: 14, B: 1, F: nil},
	&snowballRuntime.Among{Str: "edes", A: 16, B: 1, F: nil},
	&snowballRuntime.Among{Str: "endes", A: 16, B: 1, F: nil},
	&snowballRuntime.Among{Str: "enes", A: 16, B: 1, F: nil},
	&snowballRuntime.Among{Str: "hetenes", A: 19, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ens", A: 14, B: 1, F: nil},
	&snowballRuntime.Among{Str: "hetens", A: 21, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ers", A: 14, B: 2, F: nil},
	&snowballRuntime.Among{Str: "ets", A: 14, B: 1, F: nil},
	&snowballRuntime.Among{Str: "et", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "het", A: 25, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ert", A: -1, B: 4, F: nil},
	&snowballRuntime.Among{Str: "ast", A: -1, B: 1, F: nil},
}

var A_2 = []*snowballRuntime.Among{
	&snowballRuntime.Among{Str: "dt", A: -1, B: -1, F: nil},
	&snowballRuntime.Among{Str: "vt", A: -1, B: -1, F: nil},
}

var A_3 = []*snowballRuntime.Among{
	&snowballRuntime.Among{Str: "leg", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "eleg", A: 0, B: 1, F: nil},
	&snowballRuntime.Among{Str: "ig", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "eig", A: 2, B: 1, F: nil},
	&snowballRuntime.Among{Str: "lig", A: 2, B: 1, F: nil},
	&snowballRuntime.Among{Str: "elig", A: 4, B: 1, F: nil},
	&snowballRuntime.Among{Str: "els", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "lov", A: -1, B: 1, F: nil},
	&snowballRuntime.Among{Str: "elov", A: 7, B: 1, F: nil},
	&snowballRuntime.Among{Str: "slov", A: 7, B: 1, F: nil},
	&snowballRuntime.Among{Str: "hetslov", A: 9, B: 1, F: nil},
}

var G_v = []byte{17, 65, 16, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 48, 2, 142}

var G_s_ending = []byte{119, 125, 148, 1}

type Context struct {
	i_x  int
	i_p1 int
}

func r_mark_regions(env *snowballRuntime.Env, ctx interface{}) bool {
	context := ctx.(*Context)
	_ = context
	context.i_p1 = env.Limit
	var v_1 = env.Cursor
	if !env.Hop(3) {
		return false
	}
	context.i_x = env.Cursor
	env.Cursor = v_1
	if !env.GoOutGrouping(G_v, 97, 248) {
		return false
	}
	env.NextChar()
	if !env.GoInGrouping(G_v, 97, 248) {
		return false
	}
	env.NextChar()
	context.i_p1 = env.Cursor
lab0:
	for {
		if context.i_p1 >= context.i_x {
			break lab0
		}
		context.i_p1 = context.i_x
		break lab0
	}
	return true
}

func r_main_suffix(env *snowballRuntime.Env, ctx interface{}) bool {
	context := ctx.(*Context)
	_ = context
	var among_var int32
	if env.Cursor < context.i_p1 {
		return false
	}
	var v_1 = env.LimitBackward
	env.LimitBackward = context.i_p1
	env.Ket = env.Cursor
	among_var = env.FindAmongB(A_1, context)
	if among_var == 0 {
		env.LimitBackward = v_1
		return false
	}
	env.Bra = env.Cursor
	env.LimitBackward = v_1
	switch among_var {
	case 1:
		if !env.SliceDel() {
			return false
		}
	case 2:
		among_var = env.FindAmongB(A_0, context)
		switch among_var {
		case 1:
			if !env.SliceDel() {
				return false
			}
		}
	case 3:
	lab0:
		for {
			var v_2 = env.Limit - env.Cursor
		lab1:
			for {
				if !env.InGroupingB(G_s_ending, 98, 122) {
					break lab1
				}
				break lab0
			}
			env.Cursor = env.Limit - v_2
		lab2:
			for {
				if !env.EqSB("r") {
					break lab2
				}
				var v_3 = env.Limit - env.Cursor
			lab3:
				for {
					if !env.EqSB("e") {
						break lab3
					}
					break lab2
				}
				env.Cursor = env.Limit - v_3
				break lab0
			}
			env.Cursor = env.Limit - v_2
			if !env.EqSB("k") {
				return false
			}
			if !env.OutGroupingB(G_v, 97, 248) {
				return false
			}
			break lab0
		}
		if !env.SliceDel() {
			return false
		}
	case 4:
		if !env.SliceFrom("er") {
			return false
		}
	}
	return true
}

func r_consonant_pair(env *snowballRuntime.Env, ctx interface{}) bool {
	context := ctx.(*Context)
	_ = context
	var v_1 = env.Limit - env.Cursor
	if env.Cursor < context.i_p1 {
		return false
	}
	var v_2 = env.LimitBackward
	env.LimitBackward = context.i_p1
	env.Ket = env.Cursor
	if env.FindAmongB(A_2, context) == 0 {
		env.LimitBackward = v_2
		return false
	}
	env.Bra = env.Cursor
	env.LimitBackward = v_2
	env.Cursor = env.Limit - v_1
	if env.Cursor <= env.LimitBackward {
		return false
	}
	env.PrevChar()
	env.Bra = env.Cursor
	if !env.SliceDel() {
		return false
	}
	return true
}

func r_other_suffix(env *snowballRuntime.Env, ctx interface{}) bool {
	context := ctx.(*Context)
	_ = context
	if env.Cursor < context.i_p1 {
		return false
	}
	var v_1 = env.LimitBackward
	env.LimitBackward = context.i_p1
	env.Ket = env.Cursor
	if env.FindAmongB(A_3, context) == 0 {
		env.LimitBackward = v_1
		return false
	}
	env.Bra = env.Cursor
	env.LimitBackward = v_1
	if !env.SliceDel() {
		return false
	}
	return true
}

func Stem(env *snowballRuntime.Env) bool {
	var context = &Context{
		i_x:  0,
		i_p1: 0,
	}
	_ = context
	var v_1 = env.Cursor
	r_mark_regions(env, context)
	env.Cursor = v_1
	env.LimitBackward = env.Cursor
	env.Cursor = env.Limit
	var v_2 = env.Limit - env.Cursor
	r_main_suffix(env, context)
	env.Cursor = env.Limit - v_2
	var v_3 = env.Limit - env.Cursor
	r_consonant_pair(env, context)
	env.Cursor = env.Limit - v_3
	var v_4 = env.Limit - env.Cursor
	r_other_suffix(env, context)
	env.Cursor = env.Limit - v_4
	env.Cursor = env.LimitBackward
	return true
}

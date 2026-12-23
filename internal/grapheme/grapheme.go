// Package grapheme segments UTF-8 text into UAX #29 extended grapheme clusters.
// Adapted from github.com/rivo/uniseg v0.4.7 (MIT License, Copyright (c) 2019 Oliver Kuederle;
// see LICENSE.txt) with packed uint64 property ranges and without width/word/sentence/line tables.
package grapheme

import "unicode/utf8"

const (
	prAny = iota
	prPrepend
	prCR
	prLF
	prControl
	prExtend
	prRegionalIndicator
	prSpacingMark
	prL
	prV
	prT
	prLV
	prLVT
	prZWJ
	prExtendedPictographic
)

const (
	grAny = iota
	grCR
	grControlLF
	grL
	grLVV
	grLVTT
	grPrepend
	grExtendedPictographic
	grExtendedPictographicZWJ
	grRIOdd
	grRIEven
)

const (
	grNoBoundary = iota
	grBoundary
)

const (
	shiftPropState = 4
	maskState      = 0xf
)

func property(r rune) int {
	ur := uint64(r)
	lo, hi := 0, len(graphemeTable)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		entry := graphemeTable[mid]
		start := entry >> 40
		end := (entry >> 16) & 0xffffff
		if ur < start {
			hi = mid
		} else if ur > end {
			lo = mid + 1
		} else {
			return int(entry & 0xff)
		}
	}
	return prAny
}

func grTransitions(state, prop int) (int, int, int) {
	switch uint64(state) | uint64(prop)<<32 {
	case grAny | prCR<<32:
		return grCR, grBoundary, 50
	case grAny | prLF<<32, grAny | prControl<<32:
		return grControlLF, grBoundary, 50
	case grCR | prAny<<32, grControlLF | prAny<<32:
		return grAny, grBoundary, 40
	case grCR | prLF<<32:
		return grControlLF, grNoBoundary, 30
	case grAny | prL<<32:
		return grL, grBoundary, 9990
	case grL | prL<<32:
		return grL, grNoBoundary, 60
	case grL | prV<<32, grL | prLV<<32:
		return grLVV, grNoBoundary, 60
	case grL | prLVT<<32:
		return grLVTT, grNoBoundary, 60
	case grAny | prLV<<32, grAny | prV<<32:
		return grLVV, grBoundary, 9990
	case grLVV | prV<<32:
		return grLVV, grNoBoundary, 70
	case grLVV | prT<<32:
		return grLVTT, grNoBoundary, 70
	case grAny | prLVT<<32, grAny | prT<<32:
		return grLVTT, grBoundary, 9990
	case grLVTT | prT<<32:
		return grLVTT, grNoBoundary, 80
	case grAny | prExtend<<32, grAny | prZWJ<<32:
		return grAny, grNoBoundary, 90
	case grAny | prSpacingMark<<32:
		return grAny, grNoBoundary, 91
	case grAny | prPrepend<<32:
		return grPrepend, grBoundary, 9990
	case grPrepend | prAny<<32:
		return grAny, grNoBoundary, 92
	case grAny | prExtendedPictographic<<32:
		return grExtendedPictographic, grBoundary, 9990
	case grExtendedPictographic | prExtend<<32:
		return grExtendedPictographic, grNoBoundary, 110
	case grExtendedPictographic | prZWJ<<32:
		return grExtendedPictographicZWJ, grNoBoundary, 110
	case grExtendedPictographicZWJ | prExtendedPictographic<<32:
		return grExtendedPictographic, grNoBoundary, 110
	case grAny | prRegionalIndicator<<32:
		return grRIOdd, grBoundary, 9990
	case grRIOdd | prRegionalIndicator<<32:
		return grRIEven, grNoBoundary, 120
	case grRIEven | prRegionalIndicator<<32:
		return grRIOdd, grBoundary, 120
	default:
		return -1, -1, -1
	}
}

func transitionState(state int, r rune) (newState, prop int, boundary bool) {
	prop = property(r)
	nextState, nextProp, _ := grTransitions(state, prop)
	if nextState >= 0 {
		return nextState, prop, nextProp == grBoundary
	}
	anyPropState, anyPropProp, anyPropRule := grTransitions(state, prAny)
	anyStateState, anyStateProp, anyStateRule := grTransitions(grAny, prop)
	if anyPropState >= 0 && anyStateState >= 0 {
		newState = anyStateState
		boundary = anyStateProp == grBoundary
		if anyPropRule < anyStateRule {
			boundary = anyPropProp == grBoundary
		}
		return
	}
	if anyPropState >= 0 {
		return anyPropState, prop, anyPropProp == grBoundary
	}
	if anyStateState >= 0 {
		return anyStateState, prop, anyStateProp == grBoundary
	}
	return grAny, prop, true
}

// FirstInString returns the leading extended grapheme cluster of str, the
// remaining suffix and the updated parser state (pass -1 on the first call).
func FirstInString(str string, state int) (cluster, rest string, newState int) {
	if len(str) == 0 {
		return "", "", state
	}
	r, length := utf8.DecodeRuneInString(str)
	if len(str) <= length {
		var prop int
		if state < 0 {
			prop = property(r)
		} else {
			prop = state >> shiftPropState
		}
		return str, "", grAny | (prop << shiftPropState)
	}
	if state < 0 {
		state, _, _ = transitionState(state, r)
	}
	for {
		r, l := utf8.DecodeRuneInString(str[length:])
		var prop int
		var boundary bool
		state, prop, boundary = transitionState(state&maskState, r)
		if boundary {
			return str[:length], str[length:], state | (prop << shiftPropState)
		}
		length += l
		if len(str) <= length {
			return str, "", grAny | (prop << shiftPropState)
		}
	}
}

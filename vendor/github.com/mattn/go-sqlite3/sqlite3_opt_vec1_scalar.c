// Copyright (C) 2026 Yasuhiro Matsumoto <mattn.jp@gmail.com>.
//
// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

//go:build sqlite_vec1

// Like the amalgamation, disable assert() unless SQLITE_DEBUG is set.
#if !defined(NDEBUG) && !defined(SQLITE_DEBUG)
# define NDEBUG 1
#endif

// vec1 expects -O3 (see main.mk in the SQLite source tree).
#if defined(__GNUC__) && !defined(__clang__)
# pragma GCC optimize("O3")
#endif

// vec1.c declares the Vec1Tab typedef twice, which is only valid in C11.
#if defined(__clang__)
# pragma clang diagnostic ignored "-Wtypedef-redefinition"
#endif

#define VEC1_STATIC 1
#define sqlite3_extension_init sqlite3_vec1_init

// On amd64 this translation unit is the scalar fallback and also contains
// the runtime CPU dispatch to the AVX2 variant in sqlite3_opt_vec1_avx2.c.
#if defined(__x86_64__) && (defined(__GNUC__) || defined(__clang__))
# define VEC1SIMD SCALAR
#endif

#include "sqlite3-vec1.h"

package geministable2

import (
	"github.com/hivehelsinki/hive-arena/arena"
)

func (e *pvpEngine) ensureSealBufs() {
	n := e.n
	if len(e.sealReach) != n {
		e.sealReach = make([]int, n)
		e.sealSrc = make([]bool, n)
		e.sealSnk = make([]bool, n)
		e.sealCap = make([]bool, n)
		e.sealFint = make([]int16, n)
		e.sealFlow = make([][6]int16, n)
		e.sealVis = make([]bool, 2*n)
		e.sealPrev = make([]int, 2*n)
		e.sealTag = make([]int8, 2*n)
		e.sealQ = make([]int, 0, 2*n)
	}
}

// findBeeSeals computes a small vertex min-cut (<= 3 hexes) separating enemy hives'
// adjacent ground from our hives' adjacent ground and live reachable fields, and
// adds those choke hexes as high-value bee-sealing posts.
func (e *pvpEngine) findBeeSeals(w *World) {
	e.sealHeld = false
	for fi := range e.fields {
		e.fields[fi].sealIn = false
	}
	if !w.mapKnown || len(e.hives) == 0 || len(e.enemyHives) == 0 {
		e.sealHexes = e.sealHexes[:0]
		return
	}
	e.ensureSealBufs()
	n := e.n
	reach := e.sealReach
	for i := range reach {
		reach[i] = pvpInf
	}
	q := e.sealQ[:0]
	for _, h := range e.hives {
		for d := 0; d < 6; d++ {
			c := w.adj[h][d]
			if c >= 0 && e.isPassable(w, c) && !e.pillar[c] && reach[c] == pvpInf {
				reach[c] = 0
				q = append(q, c)
			}
		}
	}
	for k := 0; k < len(q); k++ {
		c := q[k]
		for d := 0; d < 6; d++ {
			m := w.adj[c][d]
			if m >= 0 && e.isPassable(w, m) && !e.pillar[m] && reach[m] == pvpInf {
				reach[m] = reach[c] + 1
				q = append(q, m)
			}
		}
	}
	e.sealQ = q

	src, snk, cp := e.sealSrc, e.sealSnk, e.sealCap
	for i := 0; i < n; i++ {
		src[i], snk[i], cp[i] = false, false, false
	}
	for _, h := range e.enemyHives {
		for d := 0; d < 6; d++ {
			c := w.adj[h][d]
			if c >= 0 && e.isPassable(w, c) {
				src[c] = true
			}
		}
	}
	for _, h := range e.hives {
		for d := 0; d < 6; d++ {
			c := w.adj[h][d]
			if c >= 0 && e.isPassable(w, c) {
				snk[c] = true
			}
		}
	}
	for fi := range e.fields {
		f := &e.fields[fi]
		if f.alive && reach[f.hex] < pvpInf {
			snk[f.hex] = true
		}
	}
	for i := 0; i < n; i++ {
		if src[i] && snk[i] {
			e.sealHexes = e.sealHexes[:0]
			return
		}
		enemyOn := false
		if ent := w.entity[i]; ent != nil && ent.Type == arena.BEE && ent.Player != w.player {
			enemyOn = true
		}
		cp[i] = e.isPassable(w, i) && reach[i] < pvpInf && !src[i] && !snk[i] && !enemyOn
	}
	// SealOnFields: allow our bee standing on a sink field to serve as part of the cut.
	for fi := range e.fields {
		c := e.fields[fi].hex
		if snk[c] && e.isPassable(w, c) {
			if ent := w.entity[c]; ent == nil || ent.Type != arena.BEE || ent.Player == w.player {
				cp[c] = true
			}
		}
	}

	cut := e.minCut(w, src, snk, cp, 3)
	e.sealHexes = append(e.sealHexes[:0], cut...)
	if len(cut) == 0 {
		return
	}

	stake := 0.0
	for fi := range e.fields {
		f := &e.fields[fi]
		if f.alive && reach[f.hex] < pvpInf {
			f.sealIn = true
			stake += f.stake
		}
	}
	risk := (e.sealHit + 0.0005*20000.0) / (e.sealExpo + 20000.0)
	v := 8.0 * risk * stake / float64(len(cut))
	if v < 0.004 {
		return
	}
	for _, c := range cut {
		dup := false
		for j := range e.posts {
			if e.posts[j].hex == c {
				e.posts[j].val += v
				dup = true
				break
			}
		}
		if !dup {
			dist := make([]int, n)
			e.bfsFromHexes(w, dist, []int{c})
			e.posts = append(e.posts, pPost{
				hex:    c,
				val:    v,
				stable: 1.0,
				dist:   dist,
			})
		}
	}
}

func (e *pvpEngine) minCut(w *World, src, snk, cp []bool, maxCap int) []int {
	n := e.n
	fint, flow := e.sealFint, e.sealFlow
	for i := 0; i < n; i++ {
		fint[i] = 0
		flow[i] = [6]int16{}
	}
	vis, prev, tag := e.sealVis, e.sealPrev, e.sealTag
	search := func() int {
		clear(vis)
		q := e.sealQ[:0]
		for i := 0; i < n; i++ {
			if src[i] && e.isPassable(w, i) {
				s := 2 * i
				vis[s], prev[s], tag[s] = true, -1, 0
				q = append(q, s)
			}
		}
		for k := 0; k < len(q); k++ {
			s := q[k]
			v := s / 2
			if s&1 == 0 {
				if o := s + 1; !vis[o] && (!cp[v] || fint[v] == 0) {
					vis[o], prev[o], tag[o] = true, s, 1
					q = append(q, o)
				}
				for d := 0; d < 6; d++ {
					u := w.adj[v][d]
					if u < 0 || !e.isPassable(w, u) {
						continue
					}
					du := (d + 3) % 6
					if o := 2*u + 1; !vis[o] && flow[u][du] > 0 {
						vis[o], prev[o], tag[o] = true, s, int8(9+du)
						q = append(q, o)
					}
				}
				continue
			}
			if snk[v] {
				return s
			}
			if i := s - 1; !vis[i] && fint[v] > 0 {
				vis[i], prev[i], tag[i] = true, s, 2
				q = append(q, i)
			}
			for d := 0; d < 6; d++ {
				u := w.adj[v][d]
				if u < 0 || !e.isPassable(w, u) {
					continue
				}
				if i := 2 * u; !vis[i] {
					vis[i], prev[i], tag[i] = true, s, int8(3+d)
					q = append(q, i)
				}
			}
		}
		return -1
	}

	total := 0
	for {
		end := search()
		if end < 0 {
			break
		}
		total++
		if total > maxCap {
			return nil
		}
		for s := end; prev[s] >= 0; s = prev[s] {
			v, t := s/2, tag[s]
			switch {
			case t == 1:
				fint[v]++
			case t == 2:
				fint[v]--
			case t >= 3 && t < 9:
				p := prev[s] / 2
				flow[p][t-3]++
			case t >= 9:
				flow[v][t-9]--
			}
		}
	}
	if total == 0 {
		return nil
	}
	var out []int
	for i := 0; i < n; i++ {
		if vis[2*i] && !vis[2*i+1] {
			out = append(out, i)
		}
	}
	return out
}

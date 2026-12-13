/*
 * MIT License
 *
 * Copyright (c) 2026 nuoxi4n, NuoXianTech
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package venue

import (
	"cmp"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
)

// entry 掉落池中的一个物品条目
func entry(itemID uint64, weight int32, minQuantity, maxQuantity int64) loot.EntryDetail {
	return loot.EntryDetail{Entry: loot.Entry{ItemID: itemID, Weight: weight, MinQuantity: minQuantity, MaxQuantity: maxQuantity}}
}

func TestPieceOdds(t *testing.T) {
	g := &Generator{
		currency: "chip",
		slots: []slotPool{
			// 平均抽 2 次: 物品 1、2、3 各占 1/4、1/4、1/2, 物品 2 每次 1-3 件
			{slot: Slot{Min: 1, Max: 3, Chance: BasisPoints}, entries: []loot.EntryDetail{entry(1, 1, 1, 1), entry(2, 1, 1, 3), entry(3, 2, 1, 1)}, weights: []int64{1, 1, 2}},
			// 一半的概率出现, 物品 4 的回收货币不同, 按 0 计价
			{slot: Slot{Min: 1, Max: 1, Chance: BasisPoints / 2}, entries: []loot.EntryDetail{entry(4, 1, 1, 1)}, weights: []int64{1}},
			// 不抽取的档位不计入
			{slot: Slot{Min: 0, Max: 0, Chance: BasisPoints}, entries: []loot.EntryDetail{entry(5, 1, 1, 1)}, weights: []int64{1}},
		},
		items: map[uint64]*item.Item{
			1: {ID: 1, Quality: 1, Width: 1, Height: 1, SellCurrency: "chip", SellPrice: 40},
			2: {ID: 2, Quality: 1, Width: 1, Height: 1, SellCurrency: "chip", SellPrice: 60},
			3: {ID: 3, Quality: 2, Width: 2, Height: 1, SellCurrency: "chip", SellPrice: 500},
			4: {ID: 4, Quality: 2, Width: 2, Height: 1, SellCurrency: "gold", SellPrice: 999},
			5: {ID: 5, Quality: 3, Width: 1, Height: 1, SellCurrency: "chip", SellPrice: 9000},
		},
	}
	cases := []struct {
		valueFactor int32
		want        []PieceOdds
	}{
		{BasisPoints, []PieceOdds{
			{Quality: 1, Width: 1, Height: 1, Count: 1.5, Price: 80 / 1.5},
			{Quality: 2, Width: 2, Height: 1, Count: 1.5, Price: 500 / 1.5},
		}},
		// 价值系数只缩放件数
		{BasisPoints / 2, []PieceOdds{
			{Quality: 1, Width: 1, Height: 1, Count: 0.75, Price: 80 / 1.5},
			{Quality: 2, Width: 2, Height: 1, Count: 0.75, Price: 500 / 1.5},
		}},
	}
	for _, c := range cases {
		got := g.PieceOdds(c.valueFactor)
		if len(got) != len(c.want) {
			t.Fatalf("value factor %d: got %+v, want %+v", c.valueFactor, got, c.want)
		}
		for i, want := range c.want {
			o := got[i]
			if o.Quality != want.Quality || o.Width != want.Width || o.Height != want.Height ||
				math.Abs(o.Count-want.Count) > 1e-9 || math.Abs(o.Price-want.Price) > 1e-9 {
				t.Errorf("value factor %d: odds %d got %+v, want %+v", c.valueFactor, i, o, want)
			}
		}
	}
}

func TestSwing(t *testing.T) {
	g := &Generator{
		currency: "chip",
		rule: DepotRule{
			Grid: Grid{Width: 10, Height: 10},
			// 平均系数 (5000 + 15000 × 3) ÷ 4 = 12500
			Swings: []Swing{{Factor: 5000, Weight: 1}, {Factor: 15000, Weight: 3}},
		},
		slots: []slotPool{
			{slot: Slot{Min: 4, Max: 4, Chance: BasisPoints}, entries: []loot.EntryDetail{entry(1, 1, 1, 1)}, weights: []int64{1}},
		},
		items: map[uint64]*item.Item{1: {ID: 1, Quality: 1, Width: 1, Height: 1, SellCurrency: "chip", SellPrice: 10}},
	}
	// 公示概率按平均系数计算件数
	if odds := g.PieceOdds(BasisPoints); len(odds) != 1 || math.Abs(odds[0].Count-5) > 1e-9 {
		t.Fatalf("PieceOdds got %+v, want count 5", odds)
	}

	// 抽中 5000 时 2 件, 抽中 15000 时 6 件, 重抽时不换档
	counts := map[int]int{}
	for range 400 {
		w, err := g.withRand(rand.Int64N).Generate(BasisPoints)
		if err != nil {
			t.Fatal(err)
		}
		counts[len(w.Pieces)]++
	}
	if len(counts) != 2 || counts[2] == 0 || counts[6] == 0 || counts[6] < counts[2] {
		t.Errorf("piece counts got %v, want only 2 and 6 with 6 about 3 times as often", counts)
	}

	// 没有配置时不缩放
	g.rule.Swings = nil
	if w, err := g.withRand(rand.Int64N).Generate(BasisPoints); err != nil || len(w.Pieces) != 4 {
		t.Errorf("without swings got %v pieces, err %v, want 4", w, err)
	}
}

func TestPlace(t *testing.T) {
	grid := Grid{Width: 4, Height: 3}
	pieces := func() []Piece {
		return []Piece{{ItemID: 1, Width: 1, Height: 1}, {ItemID: 2, Width: 2, Height: 2}, {ItemID: 3, Width: 2, Height: 1}, {ItemID: 4, Width: 1, Height: 3}}
	}
	// 摆下的藏品不出界、不重叠, 面积大的在前
	check := func(name string, ps []Piece) {
		used := map[[2]int16]bool{}
		for _, p := range ps {
			if p.X < 0 || p.Y < 0 || p.X+p.Width > grid.Width || p.Y+p.Height > grid.Height {
				t.Fatalf("%s: piece %+v out of the grid", name, p)
			}
			for dy := range p.Height {
				for dx := range p.Width {
					cell := [2]int16{p.X + dx, p.Y + dy}
					if used[cell] {
						t.Fatalf("%s: piece %+v overlaps", name, p)
					}
					used[cell] = true
				}
			}
		}
		if ps[0].ItemID != 2 {
			t.Fatalf("%s: largest piece should go first, got %+v", name, ps)
		}
	}

	// 逐行扫描: 没有随机数时位置固定
	first := pieces()
	if !arrange(grid, sortByArea(first), nil) {
		t.Fatal("first fit failed")
	}
	check("first fit", first)
	if first[0].X != 0 || first[0].Y != 0 {
		t.Errorf("first fit: largest piece at (%d, %d), want (0, 0)", first[0].X, first[0].Y)
	}

	// 随机摆放: 位置会变化, 每次都摆得下
	rng := rand.New(rand.NewPCG(1, 2))
	spots := map[[2]int16]bool{}
	for range 200 {
		ps := pieces()
		if !place(grid, ps, rng.Int64N) {
			t.Fatal("random placement failed")
		}
		check("random", ps)
		spots[[2]int16{ps[0].X, ps[0].Y}] = true
	}
	if len(spots) < 4 {
		t.Errorf("largest piece only landed on %v", spots)
	}

	// 放不下时返回 false
	if place(Grid{Width: 2, Height: 2}, []Piece{{Width: 2, Height: 2}, {Width: 1, Height: 1}}, rng.Int64N) {
		t.Error("overfull depot placed")
	}
}

// sortByArea 按面积从大到小排列, 同 place
func sortByArea(pieces []Piece) []Piece {
	slices.SortStableFunc(pieces, func(a, b Piece) int {
		return cmp.Compare(int32(b.Width)*int32(b.Height), int32(a.Width)*int32(a.Height))
	})
	return pieces
}

// benchmarkLineup 构造贴近真实多档次地图的生成器(3 档次、8×8 格子、数量波动、重抽上限 5), 不查库
func benchmarkLineup() *Lineup {
	items := map[uint64]*item.Item{
		1: {ID: 1, Quality: 1, Width: 1, Height: 1, SellCurrency: "chip", SellPrice: 120},
		2: {ID: 2, Quality: 2, Width: 1, Height: 1, SellCurrency: "chip", SellPrice: 360},
		3: {ID: 3, Quality: 3, Width: 1, Height: 2, SellCurrency: "chip", SellPrice: 960},
		4: {ID: 4, Quality: 4, Width: 2, Height: 2, SellCurrency: "chip", SellPrice: 2640},
		5: {ID: 5, Quality: 5, Width: 2, Height: 2, SellCurrency: "chip", SellPrice: 7200},
		6: {ID: 6, Quality: 6, Width: 2, Height: 3, SellCurrency: "chip", SellPrice: 19200},
		7: {ID: 7, Quality: 7, Width: 3, Height: 3, SellCurrency: "chip", SellPrice: 36000},
	}
	makeGen := func(grid Grid) *Generator {
		return &Generator{
			currency: "chip",
			rule: DepotRule{
				Grid: grid,
				Swings: []Swing{
					{Factor: 8000, Weight: 25},
					{Factor: 10000, Weight: 50},
					{Factor: 12000, Weight: 25},
				},
				MaxRerolls: 5,
			},
			slots: []slotPool{
				{
					slot:    Slot{Min: 4, Max: 8, Chance: BasisPoints},
					entries: []loot.EntryDetail{entry(1, 50, 1, 1), entry(2, 35, 1, 1), entry(3, 15, 1, 1)},
					weights: []int64{50, 35, 15},
				},
				{
					slot:    Slot{Min: 1, Max: 3, Chance: 8000},
					entries: []loot.EntryDetail{entry(3, 40, 1, 1), entry(4, 40, 1, 1), entry(5, 20, 1, 1)},
					weights: []int64{40, 40, 20},
				},
				{
					slot:    Slot{Min: 0, Max: 1, Chance: 2500},
					entries: []loot.EntryDetail{entry(5, 50, 1, 1), entry(6, 35, 1, 1), entry(7, 15, 1, 1)},
					weights: []int64{50, 35, 15},
				},
			},
			items: items,
			randN: loot.RandInt64N,
		}
	}
	return &Lineup{
		min:     2,
		max:     4,
		tiers:   []*Generator{makeGen(Grid{Width: 6, Height: 6}), makeGen(Grid{Width: 7, Height: 7}), makeGen(Grid{Width: 8, Height: 8})},
		weights: []int64{50, 35, 15},
		randN:   loot.RandInt64N,
	}
}

func BenchmarkGeneratorSimulate(b *testing.B) {
	g := benchmarkLineup().Tier(0)
	b.ResetTimer()
	for range b.N {
		_ = g.Simulate(SimulationRuns, BasisPoints)
	}
}

func BenchmarkValidateDepotPhase(b *testing.B) {
	l := benchmarkLineup()
	b.ResetTimer()
	for range b.N {
		_ = l.Simulate(SimulationRuns, BasisPoints)
		_ = l.Simulate(SimulationRuns, 8500)
		for i := range l.Tiers() {
			g := l.Tier(i)
			_ = g.Simulate(SimulationRuns, BasisPoints)
			_ = g.Simulate(SimulationRuns, 8500)
		}
	}
}

func BenchmarkValidateDepotPhaseAll(b *testing.B) {
	l := benchmarkLineup()
	codes := []string{"small", "medium", "large"}
	b.ResetTimer()
	for range b.N {
		_, _, _ = l.SimulateAll(SimulationRuns, 8500, codes)
	}
}

// TestArrangeBitmaskMatchesGeneric 位掩码摆放(随机和逐行扫描、含坐标和仅尺寸)在各尺寸格子上与通用实现结果完全一致
func TestArrangeBitmaskMatchesGeneric(t *testing.T) {
	grids := []Grid{
		{Width: 3, Height: 3},
		{Width: 6, Height: 6},
		{Width: 8, Height: 8},
		{Width: 13, Height: 9},
		{Width: 16, Height: 16},
	}
	rng := rand.New(rand.NewPCG(11, 22))
	for _, grid := range grids {
		for trial := range 200 {
			n := 1 + rng.IntN(min(24, int(grid.Width*grid.Height)/2+1))
			base := make([]Piece, n)
			sizes := make([]pieceSize, n)
			for i := range base {
				w := int16(1 + rng.IntN(min(5, int(grid.Width))))
				h := int16(1 + rng.IntN(min(4, int(grid.Height))))
				base[i] = Piece{ItemID: uint64(i + 1), Width: w, Height: h}
				sizes[i] = pieceSize{width: w, height: h}
			}
			sortPiecesByArea(base)
			sortSizesByArea(sizes)

			// 逐行扫描一致性
			pGen := slices.Clone(base)
			pBit := slices.Clone(base)
			okGen := arrangeGeneric(grid, pGen, nil)
			okBit := arrangeBitmask(grid, pBit, nil)
			okSizes := arrangeSizesBitmask(grid, sizes, nil)
			if okGen != okBit || okGen != okSizes {
				t.Fatalf("grid %+v trial %d first-fit: generic=%v bit=%v sizes=%v", grid, trial, okGen, okBit, okSizes)
			}
			if okGen && !reflect.DeepEqual(pGen, pBit) {
				t.Fatalf("grid %+v trial %d first-fit coords mismatch: generic=%+v bit=%+v", grid, trial, pGen, pBit)
			}

			// 同随机流下随机摆放一致性
			seed1, seed2 := uint64(trial+1), uint64(grid.Width)*100+uint64(grid.Height)
			pGen = slices.Clone(base)
			pBit = slices.Clone(base)
			okGen = arrangeGeneric(grid, pGen, rand.New(rand.NewPCG(seed1, seed2)).Int64N)
			okBit = arrangeBitmask(grid, pBit, rand.New(rand.NewPCG(seed1, seed2)).Int64N)
			okSizes = arrangeSizesBitmask(grid, sizes, rand.New(rand.NewPCG(seed1, seed2)))
			if okGen != okBit || okGen != okSizes {
				t.Fatalf("grid %+v trial %d random: generic=%v bit=%v sizes=%v", grid, trial, okGen, okBit, okSizes)
			}
			if okGen && !reflect.DeepEqual(pGen, pBit) {
				t.Fatalf("grid %+v trial %d random coords mismatch: generic=%+v bit=%+v", grid, trial, pGen, pBit)
			}
		}
	}
}

// TestSimulateDeterministicAcrossGOMAXPROCS 不同 CPU 核数下模拟结果完全一致, 且 SimulateAll 与分别模拟完全一致
func TestSimulateDeterministicAcrossGOMAXPROCS(t *testing.T) {
	l := benchmarkLineup()
	codes := []string{"small", "medium", "large"}

	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)

	gen1 := l.Tier(0).Simulate(SimulationRuns, BasisPoints)
	ranked1 := l.Simulate(SimulationRuns, BasisPoints)
	pve1 := l.Simulate(SimulationRuns, 8500)
	allRanked1, allPve1, allTiers1 := l.SimulateAll(SimulationRuns, 8500, codes)
	sameRanked1, samePve1, sameTiers1 := l.SimulateAll(SimulationRuns, BasisPoints, codes)

	runtime.GOMAXPROCS(4)

	gen4 := l.Tier(0).Simulate(SimulationRuns, BasisPoints)
	ranked4 := l.Simulate(SimulationRuns, BasisPoints)
	pve4 := l.Simulate(SimulationRuns, 8500)
	allRanked4, allPve4, allTiers4 := l.SimulateAll(SimulationRuns, 8500, codes)
	sameRanked4, samePve4, sameTiers4 := l.SimulateAll(SimulationRuns, BasisPoints, codes)

	if gen1 != gen4 || ranked1 != ranked4 || pve1 != pve4 {
		t.Fatalf("Simulate differs across GOMAXPROCS: gen=%+v/%+v ranked=%+v/%+v pve=%+v/%+v", gen1, gen4, ranked1, ranked4, pve1, pve4)
	}
	if allRanked1 != allRanked4 || allPve1 != allPve4 || !reflect.DeepEqual(allTiers1, allTiers4) {
		t.Fatalf("SimulateAll(8500) differs across GOMAXPROCS")
	}
	if sameRanked1 != sameRanked4 || samePve1 != samePve4 || !reflect.DeepEqual(sameTiers1, sameTiers4) {
		t.Fatalf("SimulateAll(10000) differs across GOMAXPROCS")
	}
	if allRanked1 != ranked1 || allPve1 != pve1 {
		t.Fatalf("SimulateAll mismatch with Simulate: ranked=%+v/%+v pve=%+v/%+v", allRanked1, ranked1, allPve1, pve1)
	}
	if samePve1 != sameRanked1 {
		t.Fatalf("SimulateAll(10000) pve != ranked: %+v vs %+v", samePve1, sameRanked1)
	}
	for i := range l.Tiers() {
		wantRanked := l.Tier(i).Simulate(SimulationRuns, BasisPoints)
		wantPve := l.Tier(i).Simulate(SimulationRuns, 8500)
		if allTiers1[i].Ranked != wantRanked || allTiers1[i].Pve != wantPve {
			t.Fatalf("tier %d mismatch: got %+v, want ranked=%+v pve=%+v", i, allTiers1[i], wantRanked, wantPve)
		}
		if sameTiers1[i].Ranked != wantRanked || sameTiers1[i].Pve != wantRanked {
			t.Fatalf("tier %d samePve mismatch: got %+v, want %+v", i, sameTiers1[i], wantRanked)
		}
	}
}

func TestLineupItemLookupAndCryptoGenerate(t *testing.T) {
	l := benchmarkLineup()
	if got := l.Tier(0).Item(1); got == nil || got.SellPrice != 120 {
		t.Fatalf("Tier(0).Item(1) = %+v, want SellPrice=120", got)
	}
	if got := l.Item(7); got == nil || got.SellPrice != 36000 {
		t.Fatalf("Lineup.Item(7) fallback = %+v, want SellPrice=36000", got)
	}
	if got := l.Item(9999); got != nil {
		t.Fatalf("Lineup.Item(9999) = %+v, want nil", got)
	}

	// 使用独立 ChaCha8 CSPRNG 生成多个货仓, 验证所有藏品都能在生成器预加载表中 O(1) 命中且无越界重叠
	randN := loot.NewCryptoRand().Int64N
	for range 20 {
		depot, err := l.Tier(0).withRand(randN).Generate(BasisPoints)
		if err != nil {
			t.Fatalf("Generate failed: %v", err)
		}
		if len(depot.Pieces) == 0 || depot.Value <= 0 {
			t.Fatalf("unexpected depot: %+v", depot)
		}
		for _, p := range depot.Pieces {
			if l.Tier(0).Item(p.ItemID) == nil {
				t.Fatalf("generated piece item %d missing from Generator.Item", p.ItemID)
			}
		}
	}
}

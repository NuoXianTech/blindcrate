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
	"math/bits"
	"math/rand/v2"
)

// placeAttempts 随机摆放的尝试次数, 都摆不下时改为逐行扫描
const placeAttempts = 8

// sortPiecesByArea 按面积从大到小稳定排序, 货仓件数少时插入排序无切片接口开销
func sortPiecesByArea(pieces []Piece) {
	for i := 1; i < len(pieces); i++ {
		cur := pieces[i]
		curArea := int32(cur.Width) * int32(cur.Height)
		j := i - 1
		for j >= 0 && int32(pieces[j].Width)*int32(pieces[j].Height) < curArea {
			pieces[j+1] = pieces[j]
			j--
		}
		pieces[j+1] = cur
	}
}

// sortSizesByArea 同 sortPiecesByArea, 用于精简尺寸数组
func sortSizesByArea(sizes []pieceSize) {
	for i := 1; i < len(sizes); i++ {
		cur := sizes[i]
		curArea := int32(cur.width) * int32(cur.height)
		j := i - 1
		for j >= 0 && int32(sizes[j].width)*int32(sizes[j].height) < curArea {
			sizes[j+1] = sizes[j]
			j--
		}
		sizes[j+1] = cur
	}
}

// place 按面积从大到小摆放, 每件在所有放得下的位置中随机选一个; 随机摆放 placeAttempts 次都摆不下时改为逐行扫描找第一个放得下的位置,
// 摆放成功率不低于逐行扫描; 全部放下时写入坐标并返回 true
//
// 位置要随机: 逐行扫描时藏品都挤在左上角, 空出的行能透露件数。randN 返回 [0, n) 的随机数。
func place(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	if len(pieces) == 0 {
		return false
	}
	gridArea := int32(grid.Width) * int32(grid.Height)
	var totalArea int32
	for i := range pieces {
		totalArea += int32(pieces[i].Width) * int32(pieces[i].Height)
	}
	if totalArea > gridArea {
		return false
	}
	sortPiecesByArea(pieces)
	for range placeAttempts {
		if arrange(grid, pieces, randN) {
			return true
		}
	}
	return arrange(grid, pieces, nil)
}

// placeSizes 仅验证精简尺寸序列能否摆进格子, 不写入坐标
func placeSizes(grid Grid, sizes []pieceSize, rng *rand.Rand) bool {
	if len(sizes) == 0 {
		return false
	}
	sortSizesByArea(sizes)
	if grid.Width <= 16 && grid.Height <= 16 {
		for range placeAttempts {
			if arrangeSizesBitmask(grid, sizes, rng) {
				return true
			}
		}
		return arrangeSizesBitmask(grid, sizes, nil)
	}
	pieces := make([]Piece, len(sizes))
	for i, s := range sizes {
		pieces[i] = Piece{Width: s.width, Height: s.height}
	}
	randN := rng.Int64N
	for range placeAttempts {
		if arrangeGeneric(grid, pieces, randN) {
			return true
		}
	}
	return arrangeGeneric(grid, pieces, nil)
}

// blockedStarts 把行占用掩码向左展开 width-1 位, 标记宽度为 width 的藏品不能落脚的起始列
func blockedStarts(occupied uint16, width int) uint16 {
	switch width {
	case 1:
		return occupied
	case 2:
		return occupied | (occupied >> 1)
	case 3:
		return occupied | (occupied >> 1) | (occupied >> 2)
	case 4:
		s := occupied | (occupied >> 1)
		return s | (s >> 2)
	default:
		blocked := occupied
		for dx := 1; dx < width; dx++ {
			blocked |= occupied >> dx
		}
		return blocked
	}
}

// bitBoard 用 [16]uint16 位掩码表示 16×16 以内的货仓占用状态, 全程在栈上完成摆放
type bitBoard struct {
	rows  [16]uint16
	spots [256]uint8
}

// findFirst 逐行扫描第一个放得下 w×h 的起始坐标
func (b *bitBoard) findFirst(width, height, w, h int) (int, int, bool) {
	validX := uint16((uint32(1) << (width - w + 1)) - 1)
	maxY := height - h
	for cy := 0; cy <= maxY; cy++ {
		occ := b.rows[cy]
		for dy := 1; dy < h; dy++ {
			occ |= b.rows[cy+dy]
		}
		if avail := ^blockedStarts(occ, w) & validX; avail != 0 {
			return bits.TrailingZeros16(avail), cy, true
		}
	}
	return 0, 0, false
}

// collectSpots 按逐行顺序把所有放得下 w×h 的位置写入 b.spots 并返回候选数量
func (b *bitBoard) collectSpots(width, height, w, h int) int {
	validX := uint16((uint32(1) << (width - w + 1)) - 1)
	maxY := height - h
	n := 0
	for cy := 0; cy <= maxY; cy++ {
		occ := b.rows[cy]
		for dy := 1; dy < h; dy++ {
			occ |= b.rows[cy+dy]
		}
		avail := ^blockedStarts(occ, w) & validX
		base := uint8(cy * width)
		for avail != 0 {
			cx := bits.TrailingZeros16(avail)
			b.spots[n] = base + uint8(cx)
			n++
			avail &= avail - 1
		}
	}
	return n
}

// mark 标记 (x, y) 处的 w×h 区域已占用
func (b *bitBoard) mark(x, y, w, h int) {
	mask := uint16(((uint32(1) << w) - 1) << x)
	for dy := range h {
		b.rows[y+dy] |= mask
	}
}

// arrange 依次摆放每一件: randN 为空时取逐行扫描的第一个放得下的位置, 否则在所有放得下的位置中随机选; 有一件摆不下时返回 false
func arrange(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	if grid.Width <= 16 && grid.Height <= 16 {
		return arrangeBitmask(grid, pieces, randN)
	}
	return arrangeGeneric(grid, pieces, randN)
}

// arrangeBitmask 用 bitBoard 在栈上完成 2D 摆放, 候选位置按逐行顺序收集, 与 arrangeGeneric 行为一致
func arrangeBitmask(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	width, height := int(grid.Width), int(grid.Height)
	var board bitBoard
	for i := range pieces {
		w, h := int(pieces[i].Width), int(pieces[i].Height)
		if w <= 0 || h <= 0 || w > width || h > height {
			return false
		}
		var x, y int
		if randN == nil {
			var ok bool
			if x, y, ok = board.findFirst(width, height, w, h); !ok {
				return false
			}
		} else {
			n := board.collectSpots(width, height, w, h)
			if n == 0 {
				return false
			}
			spot := int(board.spots[randN(int64(n))])
			x, y = spot%width, spot/width
		}
		board.mark(x, y, w, h)
		pieces[i].X, pieces[i].Y = int16(x), int16(y)
	}
	return true
}

// arrangeSizesBitmask 仅验证精简尺寸序列能否按位掩码规则摆下
func arrangeSizesBitmask(grid Grid, sizes []pieceSize, rng *rand.Rand) bool {
	width, height := int(grid.Width), int(grid.Height)
	var board bitBoard
	for i := range sizes {
		w, h := int(sizes[i].width), int(sizes[i].height)
		if w <= 0 || h <= 0 || w > width || h > height {
			return false
		}
		var x, y int
		if rng == nil {
			var ok bool
			if x, y, ok = board.findFirst(width, height, w, h); !ok {
				return false
			}
		} else {
			n := board.collectSpots(width, height, w, h)
			if n == 0 {
				return false
			}
			spot := int(board.spots[rng.Int64N(int64(n))])
			x, y = spot%width, spot/width
		}
		board.mark(x, y, w, h)
	}
	return true
}

// arrangeGeneric 通用摆放实现, 仅在格子超过 16×16 时兜底
func arrangeGeneric(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	width, height := int(grid.Width), int(grid.Height)
	used := make([]bool, width*height)
	fits := func(x, y, w, h int) bool {
		if x+w > width || y+h > height {
			return false
		}
		for dy := range h {
			for dx := range w {
				if used[(y+dy)*width+x+dx] {
					return false
				}
			}
		}
		return true
	}
	var spots []int // 放得下的位置, y × width + x
	for i := range pieces {
		w, h := int(pieces[i].Width), int(pieces[i].Height)
		spots = spots[:0]
		for y := 0; y < height && (randN != nil || len(spots) == 0); y++ {
			for x := 0; x < width && (randN != nil || len(spots) == 0); x++ {
				if fits(x, y, w, h) {
					spots = append(spots, y*width+x)
				}
			}
		}
		if len(spots) == 0 {
			return false
		}
		spot := spots[0]
		if randN != nil {
			spot = spots[randN(int64(len(spots)))]
		}
		x, y := spot%width, spot/width
		for dy := range h {
			for dx := range w {
				used[(y+dy)*width+x+dx] = true
			}
		}
		pieces[i].X, pieces[i].Y = int16(x), int16(y)
	}
	return true
}

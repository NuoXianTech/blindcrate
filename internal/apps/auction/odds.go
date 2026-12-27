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

package auction

import (
	"cmp"
	"math"
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

// sizeClass 估值方式下藏品按尺寸归的类: 按尺寸时为宽和高, 按面积时为面积, 不看尺寸时都是同一类
type sizeClass struct{ width, height int16 }

func classOf(perception string, width, height int16) sizeClass {
	switch perception {
	case PerceptionArea:
		return sizeClass{width * height, 0}
	case PerceptionQuality:
		return sizeClass{}
	}
	return sizeClass{width, height}
}

// classStats 一类藏品按期望件数归一化后的回收价均值与方差
type classStats struct {
	mean     float64
	variance float64
}

// oddsModel 按公示分布预计算的只读估值模型, 供同一地图档次的大量对局模拟并发复用
type oddsModel struct {
	kinds        []venue.PieceOdds // 归一化后的藏品分布: 去重合并并按品质升序排列
	levels       []int16           // 可能出现的品质, 从低到高
	total        float64           // 期望总件数
	meanValue    float64           // 精确期望价值
	hiddenVar    float64           // 泊松未扫出价值的基准方差 sum(Count × Price²)
	expected     int64             // 四舍五入后的期望价值, 同 expectedValue
	countQuality int16             // "件数"提示统计的最低品质, 同 hintCountQuality
	allStats     classStats
	allRow       []float64

	sizeLookup [17][17]int16
	sizeKeys   []sizeClass
	sizeStats  []classStats
	sizeRows   []float64

	areaLookup [257]int16
	areaKeys   []int16
	areaStats  []classStats
	areaRows   []float64
}

// normalizeOdds 规范化公示分布: 过滤非正件数, 合并品质、尺寸和回收价完全相同的条目并按品质升序排列
func normalizeOdds(odds []venue.PieceOdds) (kinds []venue.PieceOdds, levels []int16, total, meanValue, hiddenVar float64) {
	for _, o := range odds {
		if o.Count <= 0 {
			continue
		}
		total += o.Count
		meanValue += o.Count * o.Price
		hiddenVar += o.Count * o.Price * o.Price
		merged := false
		for i := range kinds {
			k := &kinds[i]
			if k.Quality == o.Quality && k.Width == o.Width && k.Height == o.Height && k.Price == o.Price {
				k.Count += o.Count
				merged = true
				break
			}
		}
		if !merged {
			kinds = append(kinds, o)
			levels = append(levels, o.Quality)
		}
	}
	if total <= 0 {
		return nil, nil, 0, 0, 0
	}
	slices.SortFunc(kinds, func(a, b venue.PieceOdds) int {
		return cmp.Or(cmp.Compare(a.Quality, b.Quality), cmp.Compare(a.Width, b.Width), cmp.Compare(a.Height, b.Height), cmp.Compare(a.Price, b.Price))
	})
	slices.Sort(levels)
	levels = slices.Compact(levels)
	return kinds, levels, total, meanValue, hiddenVar
}

// normalizeRow 将非负权重行归一化为和为 1 的概率分布, 并返回对应的回收价均值与方差
func normalizeRow(row []float64, kinds []venue.PieceOdds, sum float64) classStats {
	var mean, second float64
	for i, k := range kinds {
		if row[i] > 0 {
			share := row[i] / sum
			row[i] = share
			mean += share * k.Price
			second += share * k.Price * k.Price
		}
	}
	return classStats{mean: mean, variance: second - mean*mean}
}

// hiddenScale 计算未扫出藏品期望件数的缩放系数(含件数推断)
func hiddenScale(hidden, inference float64, prints int, total float64) float64 {
	scale := hidden
	if seen := 1 - hidden; inference > 0 && seen > 0 {
		scale *= 1 - inference + inference*float64(prints)/(total*seen)
	}
	return scale
}

// newOddsModel 按公示分布预计算各尺寸类和面积类的归一化概率行、均值和方差; 公示分布为空时返回 nil
//
// 先通过 normalizeOdds 合并品质、尺寸和回收价完全相同的条目并按品质升序排列, 期望和方差与原分布严格等价。
func newOddsModel(odds []venue.PieceOdds) *oddsModel {
	kinds, levels, total, meanValue, hiddenVar := normalizeOdds(odds)
	if total <= 0 {
		return nil
	}
	m := &oddsModel{
		kinds:        kinds,
		levels:       levels,
		total:        total,
		meanValue:    meanValue,
		hiddenVar:    hiddenVar,
		expected:     int64(math.Round(meanValue)),
		countQuality: hintCountQuality(kinds),
	}

	kindCount := len(kinds)
	m.allRow = make([]float64, kindCount)
	for i, k := range kinds {
		m.allRow[i] = k.Count
	}
	m.allStats = normalizeRow(m.allRow, kinds, total)

	for w := range m.sizeLookup {
		for h := range m.sizeLookup[w] {
			m.sizeLookup[w][h] = -1
		}
	}
	for a := range m.areaLookup {
		m.areaLookup[a] = -1
	}

	// 按尺寸(宽、高)预计算每一类的归一化概率行和均值、方差
	for _, k := range kinds {
		sc := sizeClass{k.Width, k.Height}
		if slices.Contains(m.sizeKeys, sc) {
			continue
		}
		idx := len(m.sizeKeys)
		m.sizeKeys = append(m.sizeKeys, sc)
		if sc.width >= 0 && sc.width <= 16 && sc.height >= 0 && sc.height <= 16 {
			m.sizeLookup[sc.width][sc.height] = int16(idx)
		}
	}
	m.sizeStats = make([]classStats, len(m.sizeKeys))
	m.sizeRows = make([]float64, len(m.sizeKeys)*kindCount)
	for c, sc := range m.sizeKeys {
		row := m.sizeRows[c*kindCount : (c+1)*kindCount]
		var sum float64
		for i, k := range kinds {
			if k.Width == sc.width && k.Height == sc.height {
				row[i] = k.Count
				sum += k.Count
			}
		}
		m.sizeStats[c] = normalizeRow(row, kinds, sum)
	}

	// 按面积预计算每一类的归一化概率行和均值、方差
	for _, k := range kinds {
		area := k.Width * k.Height
		if slices.Contains(m.areaKeys, area) {
			continue
		}
		idx := len(m.areaKeys)
		m.areaKeys = append(m.areaKeys, area)
		if area >= 0 && int(area) < len(m.areaLookup) {
			m.areaLookup[area] = int16(idx)
		}
	}
	m.areaStats = make([]classStats, len(m.areaKeys))
	m.areaRows = make([]float64, len(m.areaKeys)*kindCount)
	for c, area := range m.areaKeys {
		row := m.areaRows[c*kindCount : (c+1)*kindCount]
		var sum float64
		for i, k := range kinds {
			if k.Width*k.Height == area {
				row[i] = k.Count
				sum += k.Count
			}
		}
		m.areaStats[c] = normalizeRow(row, kinds, sum)
	}

	return m
}

func (m *oddsModel) lookupSize(w, h int16) int {
	if w >= 0 && w <= 16 && h >= 0 && h <= 16 {
		return int(m.sizeLookup[w][h])
	}
	for i, sc := range m.sizeKeys {
		if sc.width == w && sc.height == h {
			return i
		}
	}
	return -1
}

func (m *oddsModel) lookupArea(w, h int16) int {
	area := int(w) * int(h)
	if area >= 0 && area < len(m.areaLookup) {
		return int(m.areaLookup[area])
	}
	for i, a := range m.areaKeys {
		if int(a) == area {
			return i
		}
	}
	return -1
}

func (m *oddsModel) classRow(perception string, w, h int16) []float64 {
	k := len(m.kinds)
	switch perception {
	case PerceptionQuality:
		return m.allRow
	case PerceptionArea:
		if idx := m.lookupArea(w, h); idx >= 0 {
			return m.areaRows[idx*k : (idx+1)*k]
		}
		return m.allRow
	default:
		if idx := m.lookupSize(w, h); idx >= 0 {
			return m.sizeRows[idx*k : (idx+1)*k]
		}
		return m.allRow
	}
}

// priorMean 不看提示(仅按公示分布与已扫出轮廓)的 O(F) 零分配先验估值
func (m *oddsModel) priorMean(footprints []Footprint, scale float64, perception string) float64 {
	mean := m.meanValue * scale
	switch perception {
	case PerceptionQuality:
		mean += float64(len(footprints)) * m.allStats.mean
	case PerceptionArea:
		for i := range footprints {
			if idx := m.lookupArea(footprints[i].Width, footprints[i].Height); idx >= 0 {
				mean += m.areaStats[idx].mean
			} else {
				mean += m.allStats.mean
			}
		}
	default:
		for i := range footprints {
			if idx := m.lookupSize(footprints[i].Width, footprints[i].Height); idx >= 0 {
				mean += m.sizeStats[idx].mean
			} else {
				mean += m.allStats.mean
			}
		}
	}
	return mean
}

// priorValue 仅有价值高低提示时的 O(F) 零分配先验期望与方差计算
func (m *oddsModel) priorValue(footprints []Footprint, scale float64, perception string) (mean, variance float64) {
	mean = m.meanValue * scale
	variance = m.hiddenVar * scale
	switch perception {
	case PerceptionQuality:
		n := float64(len(footprints))
		mean += n * m.allStats.mean
		variance += n * m.allStats.variance
	case PerceptionArea:
		for i := range footprints {
			st := m.allStats
			if idx := m.lookupArea(footprints[i].Width, footprints[i].Height); idx >= 0 {
				st = m.areaStats[idx]
			}
			mean += st.mean
			variance += st.variance
		}
	default:
		for i := range footprints {
			st := m.allStats
			if idx := m.lookupSize(footprints[i].Width, footprints[i].Height); idx >= 0 {
				st = m.sizeStats[idx]
			}
			mean += st.mean
			variance += st.variance
		}
	}
	return mean, max(variance, 0)
}

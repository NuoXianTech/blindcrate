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
	"encoding/json"

	"gorm.io/gorm"
)

// UsingPersona 返回一张引用了这个人机风格的未删除地图的代码, 没有时返回空字符串, 删除风格前调用
func UsingPersona(tx *gorm.DB, persona string) (string, error) {
	var codes []string
	err := tx.Model(&Venue{}).
		Where("bots @> ?::jsonb OR bots @> ?::jsonb", personaFilter(ModePve, persona), personaFilter(ModeRanked, persona)).
		Order("id").Limit(1).Pluck("code", &codes).Error
	if err != nil || len(codes) == 0 {
		return "", err
	}
	return codes[0], nil
}

// personaFilter 按模式匹配引用了风格的人机配置, 用于 jsonb 的 @> 查询
func personaFilter(mode, persona string) string {
	raw, _ := json.Marshal(map[string][]map[string]string{mode: {{"persona": persona}}})
	return string(raw)
}

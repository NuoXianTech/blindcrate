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

package season

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
)

func init() {
	const source = "season.current"
	engine.RegisterProvider(&condition.Providers, source, func(req engine.Request, _ []string) (map[string]string, error) {
		current, err := Current(req.Tx, req.Now)
		if err != nil {
			return nil, err
		}
		code := ""
		if current != nil {
			code = current.Code
		}
		return map[string]string{"": code}, nil
	})
	dep := engine.Dependency{Source: source}
	condition.RegisterLookup(engine.Fact[struct{}, string]{
		Key: source, Label: "当前赛季代码", Category: "赛季", Kind: engine.String,
	}, func(struct{}) engine.Dependency { return dep })
	engine.Register(&condition.Facts, engine.Fact[seasonActiveParams, bool]{
		Key: "season.active", Label: "赛季进行中", Category: "赛季", Kind: engine.Boolean,
		Collect: func(seasonActiveParams) []engine.Dependency { return []engine.Dependency{dep} },
		Resolve: func(r engine.Reader, p seasonActiveParams) (bool, error) {
			code, err := engine.Read[string](r, dep)
			return code != "" && (p.Season == AnySeason || p.Season == code), err
		},
		Describe: func(p seasonActiveParams) string {
			if p.Season == AnySeason {
				return "赛季进行中"
			}
			return "赛季「" + p.Season + "」进行中"
		},
	})
}

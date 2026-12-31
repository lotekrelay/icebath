package web

import "testing"

// inSight is whether an element lies whole inside the box that scrolls it.
func inSight(el string) string {
	return `(() => {
		const e = ` + el + `
		if (!e) return false
		let box = e.parentElement
		while (box && !(/(auto|scroll)/.test(getComputedStyle(box).overflowY) && box.scrollHeight > box.clientHeight)) box = box.parentElement
		const a = e.getBoundingClientRect(), b = box?.getBoundingClientRect()
		return !!b && a.height > 0 && a.top >= b.top - 1 && a.bottom <= b.bottom + 1
	})()`
}

// TestAChosenRowIsInSight opens lists and tables on an item far down, by an address and from another page.
func TestAChosenRowIsInSight(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "tools/item-250"})
	const current = `document.querySelector('.page:not([hidden]) .l [aria-current]')`
	r.Until("the chosen item in sight", current+`?.innerText.includes('Item 250') && `+inSight(current))
	r.Visit("board")
	r.See("The board is here.")
	r.Visit("tools/item-40")
	r.Until("another item in sight", current+`?.innerText.includes('Item 40') && `+inSight(current))

	// A row in sight stays where it is when the next one is chosen, and the focus is not moved.
	r.Until("the focus on the row", `document.activeElement === `+current)
	var before, after float64
	r.Eval(current+`.closest('.l').scrollTop`, &before)
	r.Press("ArrowDown")
	r.Until("the row below", current+`.innerText.includes('Item 41') && document.activeElement === `+current)
	r.still()
	if r.Eval(current+`.closest('.l').scrollTop`, &after); before != after {
		t.Errorf("The list moved from %v to %v, though the row was in sight.", before, after)
	}
	// Somebody who scrolled away finds the list as they left it.
	r.Eval(current+`.closest('.l').scrollTop = 0`, nil)
	r.Visit("board")
	r.See("The board is here.")
	r.Eval(`history.back()`, nil)
	r.Until("the list again", current)
	r.still()
	if r.Eval(current+`.closest('.l').scrollTop`, &after); after != 0 {
		t.Errorf("The list was scrolled to %v behind the person's back.", after)
	}

	const selected = `document.querySelector('.page:not([hidden]) tr[aria-selected=true]')`
	r.Visit("rows/row-280")
	r.Until("the chosen row of the table in sight", selected+`?.innerText.includes('Row 280') && `+inSight(selected))

	r.Visit("general?setting=gateway.slack.reactions")
	const setting = `document.querySelector('.page:not([hidden]) .set[data-key="gateway.slack.reactions"] .l')`
	r.Until("the setting in sight", `document.activeElement === `+setting+` && `+inSight(setting))
}

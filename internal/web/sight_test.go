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

// TestTheKeysWorkOnTheRowWithTheFocus lets items come to a list while the focus is in it. What the detail shows, what the keys work on and where the
// focus is stay one item.
func TestTheKeysWorkOnTheRowWithTheFocus(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "coming"})
	one := func(title string) string {
		return `document.activeElement.matches('[data-row]') && document.activeElement.innerText.trim() === '` + title + `' && document.activeElement.getAttribute('aria-current') === 'true' && shown('.d h2').innerText === '` + title + `'`
	}
	took := func(words string) string { return `shown('#took').innerText === '` + words + `'` }
	r.Until("the first item", one("Ash"))
	r.Press("Escape")

	// Another one comes above the first, which nobody chose yet.
	r.Press("c")
	r.Until("the one above", `shownAll('.l [data-row]').length === 4 && shownAll('.l [data-row]')[0].innerText.trim() === 'Alder'`)
	r.Until("the same item as before", one("Ash"))
	r.Press("x")
	r.Until("the key on the item with the focus", took("Felled Ash"))
	r.Press("Enter")
	r.Until("Enter on the same one", took("Watered Ash"))

	// The row with the focus goes, and the next item takes its place with the focus.
	r.Press("ArrowDown")
	r.Until("the next item", one("Birch"))
	r.Press("d")
	r.Until("an item with the focus", `shownAll('.l [data-row]').length === 3 && document.activeElement.matches('[data-row][aria-current=true]') && shown('.d h2').innerText === document.activeElement.innerText.trim()`)

	// A dialog makes an item, with a Tab on the way. The focus and the choice are on the new one, at once and when it comes later.
	for _, way := range []struct{ key, title string }{{"n", "Elm"}, {"m", "Fir"}} {
		r.Press("ArrowDown")
		r.Press(way.key)
		r.Until("the dialog", inDialog+` && document.activeElement.matches('input')`)
		r.Clear()
		r.Type(way.title)
		r.Press("Tab", "Enter")
		r.Until("the new item", `!`+inDialog+` && `+one(way.title))
		r.still()
		r.Until("still the new item", one(way.title)+` && location.pathname.endsWith('/`+map[string]string{"Elm": "elm", "Fir": "fir"}[way.title]+`')`)
		r.Press("x")
		r.Until("the key on the new item", took("Felled "+way.title))
	}
}

// TestTheTabKeyReachesTheRows adds a row above the one the Tab key stops at, in a table whose rows hold buttons.
func TestTheTabKeyReachesTheRows(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "rows"})
	r.Until("the rows", `shownAll('.grid [data-row]').length > 10`)
	r.Press("Escape")
	r.Eval(`shownAll('.grid [data-row]')[0].focus()`, nil)
	r.ReachBack("Add above")
	r.Press("Enter")
	r.Until("the new row", `shownAll('.grid [data-row]')[0].innerText.includes('A new row')`)
	r.Until("the focus on the button still", `document.activeElement.innerText.startsWith('Add above')`)
	r.Press("Tab", "Tab")
	r.Until("a row", `document.activeElement.matches('tr') && document.activeElement.innerText.startsWith('Row 0')`)
}

// TestAPhoneHasTheActionsOfTheHead opens the menu that holds the small buttons of a page's head, by keyboard and by the finger.
func TestAPhoneHasTheActionsOfTheHead(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "coming", Phone: true})
	took := func(words string) string { return `shown('#took').innerText === '` + words + `'` }
	r.Until("the page", `shown('.l [data-row]')`)
	r.Press("Escape")
	r.Reach("Actions")
	r.Press("Enter")
	r.Until("the actions with their keys", `(m => m && [...m.querySelectorAll('.mi')].map(e => e.innerText.replace(/\s+/g, ' ').trim()).join() === 'Refresh f,Bring in')(document.querySelector('.menu'))`)
	r.Shot("phone-actions")
	r.Until("the menu at its button and the page where it was", `(() => { const m = document.querySelector('.menu').getBoundingClientRect(), b = shown('.head-more').getBoundingClientRect(); return document.scrollingElement.scrollTop === 0 && b.top >= 0 && m.top >= b.bottom && m.top < b.bottom + 20 && m.right <= innerWidth && m.left >= 0 })()`)
	r.Press("f")
	r.Until("what the key does", took("Refreshed")+` && !document.querySelector('.menu')`)
	r.Reach("Actions")
	r.Press("Enter")
	r.Until("the menu", `document.querySelector('.menu')`)
	r.Press("ArrowDown", "Enter")
	r.Until("what the entry does", took("Brought in"))
	r.Click(".page:not([hidden]) .head-more")
	r.Until("the menu", `document.querySelector('.menu')`)
	r.Click(".menu .mi")
	r.Until("what the entry does", took("Refreshed"))
	// A wide window has the buttons themselves.
	r.Size(1440, 900)
	r.Until("the buttons and no menu", `!shown('.head-more').checkVisibility() && shownAll('.ph .btn.sm').filter(b => b.checkVisibility()).length === 2`)
}

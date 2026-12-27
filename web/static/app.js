const $ = (id) => document.getElementById(id)
const ICONS = {
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4M2 12h2m16 0h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  close: '<path d="M6 6l12 12M18 6 6 18"/>',
  edit: '<path d="M4 20h4L19 9l-4-4L4 16zM13 7l4 4"/>',
  trash: '<path d="M4 7h16M10 11v6m4-6v6M6 7l1 13h10l1-13M9 7V4h6v3"/>',
}
// Markup is only ever built from these constants; names always go through
// textContent.
function icon(name) {
  const t = document.createElement('template')
  t.innerHTML = `<svg class="i" viewBox="0 0 24 24" aria-hidden="true">${ICONS[name]}</svg>`
  return t.content.firstChild
}
function el(tag, props = {}, ...children) {
  const n = document.createElement(tag)
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v)
    else if (k === 'class') n.className = v
    else n.setAttribute(k, v === true ? '' : v)
  }
  n.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false))
  return n
}
const iconBtn = (name, label, onclick, cls = '') => el('button', { class: `icon-btn ${cls}`, type: 'button', 'aria-label': label, title: label, onclick }, icon(name))

// Wording
const LANG = 'en-GB'
const longDay = new Intl.DateTimeFormat(LANG, { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' })
const moment = new Intl.DateTimeFormat(LANG, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
const day = (d) => longDay.format(new Date(`${d}T00:00:00Z`))
const money = (cents, currency) => new Intl.NumberFormat(LANG, { style: 'currency', currency }).format(cents / 100)
const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`
const and = new Intl.ListFormat(LANG)
function repeats(s) {
  if (!s.every) return 'Once'
  return s.every === 1 ? `Every ${s.unit}` : `Every ${s.every} ${s.unit}s`
}
// "12,50" or "12.5" to cents; null when it isn't an amount.
function cents(text) {
  const m = /^(\d{1,6})(?:[.,](\d{1,2}))?$/.exec(text.trim())
  return m ? +m[1] * 100 + +(m[2] || '').padEnd(2, '0') : null
}
const plain = (c) => (c / 100).toFixed(2)

let state = null
const missing = (d) => !d.payer && !d.paid && d.amount > 0
const isOpen = (r) => r.dues.some(missing)
const name = (id) => state.names[id] || 'Someone'

async function api(path, method = 'GET', body) {
  let res
  try {
    res = await fetch(path, { method, headers: body && { 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) })
  } catch { throw new Error('The server did not answer. Is the VPN on?') }
  if (res.status === 401) { location.href = '/auth/login'; return new Promise(() => {}) }
  const out = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(out.error || `The server answered ${res.status}.`)
  return out
}
// Every change answers with the new state. A second click while one is on its
// way must not do it twice.
const pending = new Set()
let changes = 0
async function change(path, method, body, done) {
  const key = `${method} ${path}`
  if (pending.has(key)) return false
  pending.add(key)
  try {
    const next = await api(path, method, body)
    changes++
    state = next
    draw()
    if (done) toast(done)
    return true
  } catch (e) {
    toast(e.message, true)
    return false
  } finally {
    pending.delete(key)
  }
}
// Kept here: redrawing a dialog takes it off the page while it is inside.
const toasts = $('toasts')
function toast(text, bad) {
  const t = el('div', { class: bad ? 'toast bad' : 'toast' }, text)
  // An open dialog covers the page: show the message inside it.
  const host = $('confirm').open ? $('confirm') : $('drawer').open ? $('drawer') : document.body
  host.append(toasts)
  toasts.append(t)
  setTimeout(() => t.remove(), bad ? 8000 : 4000)
}
function confirm(title, text, action, run, tone = 'danger') {
  const d = $('confirm')
  d.replaceChildren(
    el('h2', { id: 'confirm-title' }, title), el('p', {}, text),
    el('div', { class: 'modal-act' },
      el('button', { class: 'btn', type: 'button', autofocus: true, onclick: () => d.close() }, 'Cancel'),
      el('button', { class: `btn ${tone}`, type: 'button', onclick: () => { d.close(); run() } }, action)))
  d.showModal()
}

// Page
function draw() {
  const { me, bills } = state
  $('who').textContent = me.name
  $('demo').hidden = !state.demo
  $('bar').hidden = !me.admin
  let own = 0
  const totals = {}
  const people = new Set()
  for (const b of bills) for (const r of b.rounds) for (const d of r.dues.filter(missing)) {
    totals[b.currency] = (totals[b.currency] || 0) + d.amount
    people.add(d.person)
    if (d.person === me.person) own++
  }
  const late = people.size
  $('hero').dataset.state = own ? 'bad' : 'good'
  $('headline').textContent = own ? `You have ${plural(own, 'payment')} to make` : late ? "You're all paid up" : bills.length ? 'Everyone is paid up' : 'No bills yet'
  $('subline').textContent = !me.person && !me.admin ? 'An admin still has to link your account to your name. Ask them, then reload this page.'
    : late ? `Still waiting for ${and.format([...people].map(name))}.` : bills.length ? 'Nothing to do until the next bill comes up.' : 'Bills you share with others show up here.'
  $('stats').replaceChildren(...Object.entries(totals).map(([c, n]) => el('div', {}, el('dt', {}, 'Still to come in'), el('dd', {}, money(n, c)))))
  $('bills').replaceChildren(...bills.map(card))
}

function remind(b, open) {
  const who = [...new Set(open.flatMap((r) => r.dues.filter(missing).map((d) => d.person)))]
  const text = who.length ? `${and.format(who.map(name))} will be tagged on Discord. This replaces today's reminder if it hasn't gone out yet.`
    : `Nobody owes anything right now, so this asks for ${day(b.next)} early. Reminders then go out every day until everyone paid.`
  confirm(`Remind about ${b.name} now?`, text, 'Send', () => change(`/api/bills/${b.id}/remind`, 'POST', undefined, 'Reminder sent'), 'primary')
}

// The bills whose earlier dates are open, to keep them open.
const unfolded = new Set()
function card(b) {
  const open = b.rounds.filter(isOpen).reverse()
  const past = b.rounds.filter((r) => !isOpen(r)).reverse()
  // With nothing open, the last round shows who paid and lets owners undo it.
  const shown = open.length ? open : past.splice(0, 1)
  const people = new Set(open.flatMap((r) => r.dues.filter(missing).map((d) => d.person))).size
  const [tone, label] = b.paused ? ['off', 'Paused'] : people ? ['warn', `${people} to pay`] : b.rounds.length ? ['good', 'Paid'] : ['off', 'Planned']
  // Dates asked for before their time, with "Remind now".
  const early = b.rounds.filter((r) => r.date > state.today && (!b.next || r.date < b.next))[0]
  const total = b.shares.reduce((n, s) => n + s.amount, 0)
  return el('article', { class: 'bill' },
    el('div', { class: 'b-head' },
      el('div', {}, el('h2', {}, b.name), el('span', { class: 'sub num' }, `${money(total, b.currency)} · ${repeats(b.schedule)}`)),
      el('span', { class: `pill ${tone}` }, label),
      state.me.admin && iconBtn('edit', `Edit ${b.name}`, () => editBill(b))),
    shown.map((r) => round(b, r)),
    el('div', { class: 'b-foot' },
      el('p', {}, b.paused ? 'No reminders while it is paused.' : early ? `Next: ${day(early.date)}, already asked for` : b.next ? `Next: ${day(b.next)} at ${b.schedule.at}` : 'Does not come back.'),
      b.note && el('p', { class: 'note' }, b.note),
      el('p', {}, b.owners.length ? `Owned by ${and.format(b.owners.map(name))}` : 'No owner: nobody can undo a payment.'),
      state.me.admin && !b.channel && el('p', { class: 'problem' }, 'No Discord channel: nobody gets reminders.'),
      b.problem && el('p', { class: 'problem' }, `Last reminder not sent: ${b.problem}. Trying again.`),
      b.channel && (b.owner || state.me.admin) && (open.length > 0 || b.next) && el('button', { class: 'btn now', type: 'button', onclick: () => remind(b, open) }, 'Remind now'),
      past.length > 0 && el('details', { open: unfolded.has(b.id), ontoggle: (e) => unfolded[e.target.open ? 'add' : 'delete'](b.id) }, el('summary', {}, plural(past.length, 'earlier date')),
        el('ul', { class: 'old' }, past.map((r) => el('li', {}, el('span', {}, day(r.date)),
          b.owner && el('button', { class: 'btn quiet', type: 'button', onclick: () => details(b, r) }, 'Details')))))))
}

function round(b, r) {
  return el('section', { class: 'round' },
    el('div', { class: 'r-head' }, el('strong', {}, day(r.date)),
      state.me.admin && iconBtn('trash', `Delete ${day(r.date)}`, () => confirm(`Delete ${day(r.date)}?`, r.date > state.today
        ? `It was asked for early. Who paid is forgotten, and everyone is asked again on ${day(r.date)}.` : `Who paid ${b.name} on that date is forgotten, and it is not asked for again.`, 'Delete',
        () => change(`/api/bills/${b.id}/rounds/${r.id}`, 'DELETE', undefined, 'Deleted').then(() => $('drawer').close())), 'delete')),
    el('ul', { class: 'dues' }, r.dues.map((d) => due(b, r, d))))
}

function due(b, r, d) {
  const self = d.person === state.me.person
  const tone = d.payer ? 'off' : d.paid || !d.amount ? 'good' : 'warn'
  const note = d.payer ? 'Pays the bill' : d.paid ? (d.by === d.person ? `Said they paid, ${moment.format(new Date(d.at))}` : `Confirmed by ${name(d.by)}, ${moment.format(new Date(d.at))}`)
    : d.amount ? 'Not paid yet' : 'Nothing to pay'
  const set = (paid) => async (e) => {
    e.target.disabled = true
    if (await change(`/api/bills/${b.id}/rounds/${r.id}/paid/${d.person}`, 'PUT', { paid })) {
      if ($('drawer').open) $('drawer').close()
    } else e.target.disabled = false
  }
  let button = null
  if (missing(d) && self) button = el('button', { class: 'btn primary', type: 'button', onclick: set(true) }, 'I paid')
  else if (missing(d) && b.owner) button = el('button', { class: 'btn', type: 'button', 'aria-label': `Mark ${name(d.person)} as paid`, onclick: set(true) }, 'Mark paid')
  else if (d.paid && !d.payer && b.owner) button = el('button', { class: 'btn quiet', type: 'button', 'aria-label': `Undo: ${name(d.person)} did not pay`, onclick: set(false) }, 'Undo')
  return el('li', {}, el('span', { class: `face ${tone}`, 'aria-hidden': 'true' }, [...name(d.person)][0]),
    el('span', { class: 'name' }, name(d.person), self && ' (you)', el('span', { class: 'sub' }, note)),
    el('span', { class: 'num' }, money(d.amount, b.currency)), button)
}

// Dialogs
function drawer(title, ...content) {
  const d = $('drawer')
  d.replaceChildren(el('div', { class: 'd-head' }, el('div', {}, el('h2', { id: 'drawer-title' }, title)), iconBtn('close', 'Close', () => d.close())), ...content)
  if (!d.open) d.showModal()
  d.scrollTop = 0
}
const details = (b, r) => drawer(b.name, round(b, r))
const field = (label, input, hint) => el('label', { class: 'field' }, el('span', {}, label), input, hint && el('small', {}, hint))
const options = (list, chosen) => list.map(([value, text]) => el('option', { value, selected: value === chosen }, text))

function editBill(b) {
  if (!state.people.length) {
    toast('Add the people first.', true)
    return showPeople()
  }
  const next = new Date(`${state.today}T00:00:00Z`)
  next.setUTCMonth(next.getUTCMonth() + 1, 1)
  const v = b || { name: '', note: '', currency: 'EUR', channel: '', paused: false, shares: [], owners: state.me.person ? [state.me.person] : [],
    schedule: { start: next.toISOString().slice(0, 10), every: 1, unit: 'month', at: '10:00' }, rounds: [] }
  const f = {
    name: el('input', { required: true, maxlength: 80, value: v.name, placeholder: 'Hetzner' }),
    note: el('textarea', { maxlength: 500, placeholder: 'How to pay you back' }, v.note),
    currency: el('select', { 'aria-label': 'Currency' }, options(state.currencies.map((c) => [c, c]), v.currency)),
    start: el('input', { type: 'date', required: true, value: v.schedule.start }),
    at: el('input', { type: 'time', required: true, value: v.schedule.at }),
    every: el('input', { type: 'number', min: 1, max: 100, value: v.schedule.every || 1, 'aria-label': 'How many' }),
    unit: el('select', { 'aria-label': 'Repeats' }, options([['once', 'Never, just once'], ['week', 'week(s)'], ['month', 'month(s)'], ['year', 'year(s)']], v.schedule.every ? v.schedule.unit : 'once')),
    paused: el('input', { type: 'checkbox', checked: v.paused }),
    current: el('input', { type: 'checkbox', checked: true }),
    // Bills from before totals were kept: what their shares add up to.
    total: el('input', { inputmode: 'decimal', placeholder: 'Total, e.g. 45.90', 'aria-label': 'Total of the bill', value: plain(v.total || v.shares.reduce((n, s) => n + s.amount, 0)) }),
    even: el('input', { type: 'checkbox', checked: Math.max(...v.shares.map((s) => s.amount), 0) - Math.min(...v.shares.map((s) => s.amount)) <= 1 || !b }),
  }
  const known = state.discord.channels
  const channels = [['', 'No reminders'], ...known.map((c) => [c.id, c.name])]
  if (v.channel && !known.some((c) => c.id === v.channel)) channels.push([v.channel, 'Current channel (the bot cannot see it)'])
  f.channel = el('select', {}, options(channels, v.channel))

  const rows = el('div', { class: 'form-rows field' })
  const total = el('span', { class: 'num' })
  const read = () => [...rows.children].map((r) => r.read())
  const sum = () => {
    const all = read()
    if (all.some((s) => s.amount === null)) return void (total.textContent = 'Check the amounts')
    const shared = all.reduce((n, s) => n + s.amount, 0)
    const off = (cents(f.total.value) || shared) - shared
    total.textContent = money(shared, f.currency.value) + (off ? ` · ${money(Math.abs(off), f.currency.value)} ${off > 0 ? 'left to share' : 'too much'}` : '')
  }
  const split = () => {
    const c = cents(f.total.value)
    const n = rows.children.length
    if (f.even.checked && c) [...rows.children].forEach((r, i) => r.write(Math.floor(c / n) + (i < c % n ? 1 : 0)))
    sum()
  }
  const addRow = (s) => {
    const who = el('select', { 'aria-label': 'Person' }, options(state.people.map((p) => [p.id, p.name]), s.person))
    const amount = el('input', { inputmode: 'decimal', value: plain(s.amount), 'aria-label': 'Amount', oninput: () => { f.even.checked = false; sum() } })
    const payer = el('input', { type: 'checkbox', checked: s.payer })
    const row = el('div', { class: 'share' }, who, amount, el('label', { class: 'check', title: 'Pays the bill itself, so is never asked for money' }, payer, 'Pays it'),
      iconBtn('close', 'Remove', () => { row.remove(); split() }))
    row.read = () => ({ person: who.value, amount: cents(amount.value), payer: payer.checked })
    row.write = (c) => { amount.value = plain(c) }
    rows.append(row)
  }
  v.shares.forEach(addRow)
  const more = () => {
    const used = read().map((s) => s.person)
    const free = state.people.find((p) => !used.includes(p.id))
    if (!free) return toast('Everyone is on the bill already. Add more people first.', true)
    addRow({ person: free.id, amount: 0, payer: false })
    split()
  }
  if (!b) more()
  f.currency.addEventListener('change', sum)
  f.total.addEventListener('input', split)
  f.even.addEventListener('change', split)
  const repeat = () => { f.every.hidden = f.unit.value === 'once' }
  f.unit.addEventListener('change', repeat)
  repeat()
  sum()
  const owners = state.people.map((p) => {
    const box = el('input', { type: 'checkbox', value: p.id, checked: v.owners.includes(p.id) })
    return el('label', { class: 'check' }, box, p.name)
  })
  const latest = v.rounds.at(-1)
  const save = async (e) => {
    e.preventDefault()
    const shares = read()
    if (shares.some((s) => s.amount === null)) return toast('Check the amounts.', true)
    const all = cents(f.total.value || '0')
    if (all === null) return toast('Check the total.', true)
    const body = {
      total: all, name: f.name.value, note: f.note.value, currency: f.currency.value, channel: f.channel.value, paused: f.paused.checked, shares,
      owners: owners.map((o) => o.firstChild).filter((o) => o.checked).map((o) => o.value),
      schedule: { start: f.start.value, every: f.unit.value === 'once' ? 0 : +f.every.value, unit: f.unit.value === 'once' ? '' : f.unit.value, at: f.at.value },
    }
    if (b) body.current = f.current.checked
    if (await change(b ? `/api/bills/${b.id}` : '/api/bills', b ? 'PUT' : 'POST', body, 'Saved')) $('drawer').close()
  }
  const { discord } = state
  const hint = !discord.configured ? 'The Discord bot is not set up yet, so nothing is sent.' : !discord.connected ? 'The Discord bot is not connected right now.' : 'Only the people who still have to pay are tagged.'
  drawer(b ? `Edit ${b.name}` : 'New bill', el('form', { class: 'form', onsubmit: save },
    field('Name', f.name),
    el('fieldset', {}, el('legend', {}, 'Who pays what'), rows,
      el('div', { class: 'line' }, el('button', { class: 'btn fit', type: 'button', onclick: more }, 'Add a person')),
      el('div', { class: 'line' }, f.total, el('div', { class: 'fit' }, f.currency), el('label', { class: 'check fit' }, f.even, 'Split equally')),
      el('div', { class: 'total' }, el('span', {}, 'Shared'), total),
      latest && isOpen(latest) && el('label', { class: 'check' }, f.current, `Also change ${day(latest.date)}, for those who haven't paid`)),
    el('fieldset', {}, el('legend', {}, 'When'),
      el('div', { class: 'line' }, field('First date', f.start), field('Time', f.at)),
      el('div', { class: 'line' }, el('span', { class: 'fit' }, 'Repeats every'), f.every, f.unit),
      el('small', {}, `The message goes out on that day, then every day until everyone paid. Times are for ${state.timezone}.`),
      el('label', { class: 'check' }, f.paused, 'Pause this bill')),
    el('div', { class: 'field' }, field('Discord channel', f.channel, hint),
      discord.invite && el('small', {}, el('a', { href: discord.invite, target: '_blank', rel: 'noreferrer' }, 'Add the bot to a server'), ', then reload this page.')),
    el('fieldset', {}, el('legend', {}, 'Owners'), el('div', { class: 'checks' }, owners),
      el('small', {}, 'Everyone can say they paid their own share. Only owners can mark others as paid or undo a payment, and they need an account linked in People.')),
    field('Note', f.note, 'Shown in the message.'),
    el('div', { class: 'form-act' },
      b && el('button', { class: 'btn quiet left', type: 'button', onclick: () => confirm(`Delete ${b.name}?`, 'The bill and the record of who paid are gone for good.', 'Delete',
        async () => { if (await change(`/api/bills/${b.id}`, 'DELETE', undefined, 'Deleted')) $('drawer').close() }) }, 'Delete'),
      b && b.channel && el('button', { class: 'btn', type: 'button', onclick: async () => {
        try { await api(`/api/bills/${b.id}/test`, 'POST'); toast('Test message sent. It tags nobody.') } catch (err) { toast(err.message, true) }
      } }, 'Send a test'),
      el('button', { class: 'btn primary', type: 'submit' }, 'Save'))))
}

function showPeople() {
  const account = (p) => state.accounts.find((a) => a.subject === p.account)
  drawer('People',
    el('ul', { class: 'people' }, state.people.map((p) => el('li', {},
      el('div', {}, el('strong', {}, p.name), el('span', { class: 'sub' },
        `${p.account ? `Signs in as ${account(p)?.username || account(p)?.name || 'someone'}` : 'No account'} · ${p.discord ? 'Tagged on Discord' : 'No Discord ID, so no tag and no button'}`)),
      iconBtn('edit', `Edit ${p.name}`, () => editPerson(p)),
      iconBtn('trash', `Delete ${p.name}`, () => confirm(`Delete ${p.name}?`, 'Only possible for someone no bill mentions.', 'Delete',
        async () => { if (await change(`/api/people/${p.id}`, 'DELETE', undefined, 'Deleted')) showPeople() }), 'delete')))),
    personForm())
}
function editPerson(p) { drawer(`Edit ${p.name}`, personForm(p)) }
function personForm(p) {
  const v = p || { name: '', discord: '', account: '' }
  const taken = new Set(state.people.filter((o) => o.id !== p?.id).map((o) => o.account))
  const f = {
    name: el('input', { required: true, maxlength: 60, value: v.name }),
    discord: el('input', { inputmode: 'numeric', value: v.discord, placeholder: '123456789012345678' }),
    account: el('select', {}, options([['', 'None'], ...state.accounts.filter((a) => !taken.has(a.subject)).map((a) => [a.subject, a.username ? `${a.name} (${a.username})` : a.name])], v.account)),
  }
  return el('form', { class: 'form', onsubmit: async (e) => {
    e.preventDefault()
    const body = { name: f.name.value, discord: f.discord.value, account: f.account.value }
    if (await change(p ? `/api/people/${p.id}` : '/api/people', p ? 'PUT' : 'POST', body, 'Saved')) showPeople()
  } },
  !p && el('h3', {}, 'Add someone'),
  field('Name', f.name),
  field('Discord user ID', f.discord, 'To tag them and let them click "I paid". In Discord: Settings, Advanced, Developer Mode; then right-click the person, Copy User ID.'),
  field('Account', f.account, 'Lets them see their bills here. They are listed once they have signed in.'),
  el('div', { class: 'form-act' }, p && el('button', { class: 'btn', type: 'button', onclick: showPeople }, 'Back'), el('button', { class: 'btn primary', type: 'submit' }, p ? 'Save' : 'Add')))
}

// Start
$('theme').append(icon('sun'))
$('theme').addEventListener('click', () => {
  const root = document.documentElement
  const light = root.dataset.theme ? root.dataset.theme === 'light' : matchMedia('(prefers-color-scheme: light)').matches
  root.dataset.theme = light ? 'dark' : 'light'
  localStorage.setItem('theme', root.dataset.theme)
})
$('drawer').addEventListener('close', () => document.body.append(toasts))
$('confirm').addEventListener('close', () => ($('drawer').open ? $('drawer') : document.body).append(toasts))
$('people').addEventListener('click', showPeople)
$('add').addEventListener('click', () => editBill())
async function refresh() {
  // A form being filled in must not change under the user.
  if (document.hidden || $('drawer').open || $('confirm').open) return
  const before = changes
  try {
    const next = await api('/api/state')
    // Something changed meanwhile: this answer may be older.
    if (before !== changes) return
    const same = state && JSON.stringify(state) === JSON.stringify(next)
    state = next
    // Drawing again would lose the focus and be read out loud each minute.
    if (!same) draw()
  } catch (e) {
    if (state) return
    $('hero').dataset.state = 'bad'
    $('headline').textContent = 'The bills could not be read'
    $('subline').textContent = e.message
  }
}
document.addEventListener('visibilitychange', refresh)
setInterval(refresh, 60e3)
refresh()

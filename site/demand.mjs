// "Static by default. Intelligent on demand.": the next stage, on the first page. The room is dark and
// still until somebody asks for something. The agent is an example of the plan, so the page says so; when
// it is released, "Next" goes away and the example has to match the real panel. MCP below it is
// released: its text and the names of its rights follow the panel (`mcp.*` in web/src/locales).
import { escape, inline } from './readme.mjs'
import { button, windowOf } from './shell.mjs'

export const nextTag = (t) => `<b class="next">${escape(t.next)}</b>`
export const motto = (lines) => `<span class="by-default">${escape(lines[0])}</span> <span class="on-demand">${escape(lines[1])}</span>`

const turned = (was, now) => `<span class="turn"><s>${escape(was)}</s><b>${escape(now)}</b></span>`
const together = (x) => x.replace(/(\d)–(\d)/g, '$1–\u2060$2') // hours stay on one line
const state = (x) => (/^\d{3}$/.test(x) ? ` class="code c-${x[0]}"` : '')
const job = (j, i, d) => `<div class="job${i ? '' : ' is-on'}" data-job>
    <div class="page"><div class="page-bar"><code><span>harbor-bakery.example.com</span>${escape(j.path)}</code><span class="pill"><b class="p-live">${escape(d.live)} <i data-number>#14</i></b><b class="p-draft">${escape(d.draft)} #15</b></span></div>
      <div class="page-in"><p class="page-nav"><b>Harbor Bakery</b>${j.nav.map((n) => `<span>${escape(n)}</span>`).join('')}${j.add ? `<span class="new">${escape(j.add)}</span>` : ''}</p>
      <h4>${Array.isArray(j.title) ? turned(...j.title) : escape(j.title)}</h4>
      <dl>${j.rows.map(([name, was, now], k) => `<div style="--i:${k}"${now ? ` class="changes${was ? '' : ' fresh'}"` : ''}><dt>${escape(name)}</dt><dd${state(was)}>${now ? turned(was, now) : `<span>${escape(was)}</span>`}</dd></div>`).join('')}</dl></div></div>
    <ul class="diff">${j.diff.map((l, k) => `<li class="${l[0] === '+' ? 'more' : 'less'}" style="--i:${k}"><i>${l[0] === '+' ? '+' : '−'}</i><code>${escape(l.slice(1))}</code></li>`).join('')}</ul>
  </div>`

export function demand({ t, version }) {
  const d = t.demand
  const details = { plan: d.jobs.map((j) => j.plan), files: d.jobs.map((j) => j.files) }
  const step = (name, i) => {
    const more = [null, details.plan, details.files][i]
    return `<li class="${i === 0 || i === 4 ? 'yours' : 'its'}"><b>${escape(name)}</b>${more ? `<span data-texts="${escape(JSON.stringify(more))}">${escape(more[0])}</span>` : ''}</li>`
  }
  const press = (kind, text, look = '') => `<button type="button" class="btn ${look}" data-${kind}><span>${escape(text)}</span></button>`
  // Without JavaScript the first example stands here finished; the script puts the light out first.
  return `<section class="room awake s1 s2 s3 s4" id="on-demand" data-room data-state="ready">
  <div class="wrap">
    <div class="room-head"><h2>${motto(d.title)}</h2>
      <div><p>${escape(d.text)}</p><p class="not-yet">${nextTag(t)} ${escape(d.notYet.replace('{version}', version))}</p></div></div>
    <div class="room-in">
      <div class="asks"><h3 id="asks">${escape(d.ask)}</h3>
        <div role="group" aria-labelledby="asks">${d.jobs.map((j, i) => `<button type="button" data-ask="${i}" aria-pressed="false"><span>${escape(together(j.ask))}</span></button>`).join('')}</div></div>
      <div class="view">
        <div class="jobs" aria-hidden="true">${d.jobs.map((j, i) => job(j, i, d)).join('')}</div>
        <div class="verdict"><p role="status" data-says="${escape(JSON.stringify(d.says))}">${escape(d.says.ready)}</p>
          <p class="actions">${press('publish', d.publish)}${press('discard', d.discard, 'quiet')}${press('back', d.back, 'quiet')}</p></div>
      </div>
      <ol class="way" aria-label="${escape(d.agentLabel)}">${d.steps.map(step).join('')}</ol>
    </div>
  </div>
</section>

<section class="mcp wrap">
  <div class="mcp-text" data-rise><h2>${escape(d.mcp.title)}</h2><p>${escape(d.mcp.text)}</p><p>${escape(d.mcp.rule)}</p></div>
  <div class="mcp-app" data-rise>${windowOf(d.mcp.window, `<ol>${d.mcp.chat.map(([who, text], i) => `<li class="by-${who}" style="--i:${i}">${escape(text)}</li>`).join('')}</ol><div class="may"><p>${escape(d.mcp.may)}</p><ul>${d.mcp.rights.map(([name, on]) => `<li${on ? '' : ' class="not"'}>${escape(name)}${on ? '' : `<span class="sr">: ${escape(d.mcp.off)}</span>`}</li>`).join('')}</ul></div>`, 'chat')}</div>
</section>

<section class="limits-of wrap">
  <div data-rise><h2>${escape(d.rules.title)}</h2><p>${escape(d.rules.text)}</p></div>
  <dl>${d.rules.items.map((x) => `<div><dt>${escape(x.name)}</dt><dd>${inline(x.text)}</dd></div>`).join('')}</dl>
</section>`
}

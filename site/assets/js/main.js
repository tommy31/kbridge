// Copy buttons copy the text of the element named by data-copy.
function setupCopy(button, read) {
  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(read());
      button.textContent = 'Copied';
    } catch {
      button.textContent = 'Copy failed';
    }
    setTimeout(() => { button.textContent = 'Copy'; }, 1500);
  });
}

document.querySelectorAll('[data-copy]').forEach((button) => {
  const target = document.getElementById(button.dataset.copy);
  if (target) setupCopy(button, () => target.textContent.trim());
});

// Documentation code blocks get a copy button.
document.querySelectorAll('.prose pre').forEach((pre) => {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'copy copy-float';
  button.textContent = 'Copy';
  pre.parentElement.classList.add('has-copy');
  pre.parentElement.insertBefore(button, pre);
  setupCopy(button, () => pre.innerText.trim());
});

// The copy button of a step copies the code block that follows it.
document.querySelectorAll('[data-copy-next]').forEach((button) => {
  setupCopy(button, () => button.parentElement.nextElementSibling.innerText.trim());
});

// The copy button of a group of tabs copies the code of the tab shown.
document.querySelectorAll('[data-copy-visible]').forEach((button) => {
  const group = button.closest('[data-tabs]');
  setupCopy(button, () => group.querySelector('[role="tabpanel"]:not([hidden])').innerText.trim());
});

// Each tab button shows the panel of the same value; nested groups keep their own buttons.
document.querySelectorAll('[data-tabs]').forEach((group) => {
  const own = (el) => el.closest('[data-tabs]') === group;
  const buttons = [...group.querySelectorAll('[data-tab]')].filter(own);
  const panels = [...group.querySelectorAll('[data-panel]')].filter(own);
  const jump = group.querySelector('[data-jump]');
  buttons.forEach((button) => {
    button.addEventListener('click', () => {
      buttons.forEach((b) => b.setAttribute('aria-selected', String(b === button)));
      panels.forEach((p) => { p.hidden = p.dataset.panel !== button.dataset.tab; });
      if (!button.closest('.selector-list')) return;
      // The address names the resource of the list, so that a link opens it; the menu of narrow screens follows.
      history.replaceState(null, '', '#' + button.dataset.tab);
      if (jump) jump.value = button.dataset.tab;
    });
  });
  // On a narrow screen a menu replaces the list.
  if (jump) {
    jump.addEventListener('change', () => buttons.find((b) => b.dataset.tab === jump.value)?.click());
  }
  // A link to a resource of the list opens its panel.
  const linked = buttons.find((b) => b.closest('.selector-list') && '#' + b.dataset.tab === location.hash);
  if (linked) linked.click();
});

// A list is narrowed by the chip chosen, a provider or a tag, and by the words typed in the search field.
// The scope names the parameter of the address that keeps the choice.
document.querySelectorAll('[data-filter-scope]').forEach((scope) => {
  const input = scope.querySelector('[data-filter]');
  const list = scope.querySelector('.selector-list');
  const chips = [...scope.querySelectorAll('[data-chip]')];
  const groups = [...list.querySelectorAll('[data-filter-group]')];
  const options = [...scope.querySelectorAll('[data-jump] [data-tags]')];
  const empty = list.querySelector('[data-filter-empty]');
  const items = [...list.querySelectorAll('[data-filter-text]')];
  const selected = () => items.find((item) => item.getAttribute('aria-selected') === 'true');
  const known = (value) => chips.some((chip) => chip.dataset.chip === value);
  const tagged = (el) => el.dataset.tags.split(' ').includes(provider);
  const param = scope.dataset.filterScope;

  // A link that names a chip opens the list on it, and so does a link to an item that has a single tag.
  const asked = new URLSearchParams(location.search).get(param) || '';
  let provider = known(asked) ? asked : '';
  const own = location.hash ? selected()?.dataset.tags || '' : '';
  if (!provider && own && !own.includes(' ')) provider = own;

  const apply = () => {
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    let shown = 0;
    groups.forEach((group) => {
      const rows = [...group.querySelectorAll('[data-filter-text]')];
      rows.forEach((item) => {
        item.hidden = (Boolean(provider) && !tagged(item)) || !words.every((w) => item.dataset.filterText.includes(w));
      });
      const visible = rows.filter((item) => !item.hidden).length;
      group.hidden = visible === 0;
      shown += visible;
    });
    options.forEach((o) => { o.hidden = o.disabled = Boolean(provider) && !tagged(o); });
    chips.forEach((chip) => chip.setAttribute('aria-pressed', String(chip.dataset.chip === provider)));
    // In the row of a narrow screen, the chosen chip stays in view.
    const pressed = chips.find((chip) => chip.dataset.chip === provider);
    const row = pressed.parentElement;
    if (row.scrollWidth > row.clientWidth) row.scrollLeft = pressed.offsetLeft - row.offsetLeft - 16;
    if (empty) empty.hidden = shown > 0;
    // The panel must never show a hidden item.
    const current = selected();
    const first = items.find((item) => !item.hidden);
    if (current && current.hidden && first) first.click();
  };

  chips.forEach((chip) => {
    chip.addEventListener('click', () => {
      provider = chip.dataset.chip;
      // The address keeps the choice, so that the filtered list can be shared.
      const url = new URL(location.href);
      if (provider) url.searchParams.set(param, provider); else url.searchParams.delete(param);
      history.replaceState(null, '', url);
      apply();
    });
  });
  input.addEventListener('input', apply);
  apply();
  // The list scrolls to the opened resource, without moving the page.
  const current = selected();
  if (current) list.scrollTop += current.getBoundingClientRect().top - list.getBoundingClientRect().top - 48;
});

// The menu button opens the navigation on small screens.
const toggle = document.querySelector('[data-nav-toggle]');
if (toggle) {
  toggle.addEventListener('click', () => {
    const open = toggle.getAttribute('aria-expanded') !== 'true';
    toggle.setAttribute('aria-expanded', String(open));
    document.body.classList.toggle('nav-open', open);
  });
}

// The switch of the header marks the site being read; any other address, such as a local build, counts as next.
const channel = document.querySelector('[data-channel]');
if (channel) {
  const links = [...channel.querySelectorAll('a')];
  const current = links.find((a) => a.dataset.host === location.hostname) || links[links.length - 1];
  current.setAttribute('aria-current', 'true');
}

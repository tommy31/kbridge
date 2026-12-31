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

// Each tab button shows the panel of the same value; nested groups keep their own buttons.
document.querySelectorAll('[data-tabs]').forEach((group) => {
  const own = (el) => el.closest('[data-tabs]') === group;
  const buttons = [...group.querySelectorAll('[data-tab]')].filter(own);
  const panels = [...group.querySelectorAll('[data-panel]')].filter(own);
  buttons.forEach((button) => {
    button.addEventListener('click', () => {
      buttons.forEach((b) => b.setAttribute('aria-selected', String(b === button)));
      panels.forEach((p) => { p.hidden = p.dataset.panel !== button.dataset.tab; });
      // Under the list on a narrow screen, the panel that the click opens is brought into view.
      const shown = panels.find((p) => !p.hidden);
      if (button.closest('.selector-list') && shown && window.matchMedia('(max-width: 900px)').matches) {
        shown.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }
      // The address names the resource of the list, so that a link opens it.
      if (button.closest('.selector-list')) history.replaceState(null, '', '#' + button.dataset.tab);
    });
  });
  // A link to a resource of the list opens its panel.
  const linked = buttons.find((b) => b.closest('.selector-list') && '#' + b.dataset.tab === location.hash);
  if (linked) {
    linked.click();
    // The list scrolls to the opened resource, without moving the page.
    const list = linked.closest('.selector-list');
    list.scrollTop += linked.getBoundingClientRect().top - list.getBoundingClientRect().top - 72;
  }
});

// The search field filters the items of its list and hides the groups left without a match.
document.querySelectorAll('[data-filter]').forEach((input) => {
  const list = input.parentElement;
  const groups = [...list.querySelectorAll('[data-filter-group]')];
  const empty = list.querySelector('[data-filter-empty]');
  input.addEventListener('input', () => {
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    let shown = 0;
    groups.forEach((group) => {
      const items = [...group.querySelectorAll('[data-filter-text]')];
      items.forEach((item) => {
        item.hidden = !words.every((w) => item.dataset.filterText.includes(w));
      });
      const visible = items.filter((item) => !item.hidden).length;
      group.hidden = visible === 0;
      shown += visible;
    });
    if (empty) empty.hidden = shown > 0;
    // The panel must never show a hidden item.
    const items = [...list.querySelectorAll('[data-filter-text]')];
    const selected = items.find((item) => item.getAttribute('aria-selected') === 'true');
    const first = items.find((item) => !item.hidden);
    if (selected && selected.hidden && first) first.click();
  });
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

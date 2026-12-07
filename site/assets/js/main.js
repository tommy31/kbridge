// Copy buttons copy the text of the element named by data-copy.
function setupCopy(button, read) {
  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(read());
      button.textContent = 'Copied';
    } catch (err) {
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

// Tabs: within a [data-tabs] group, each [data-tab] button shows the [data-panel] with the
// same value. Nested groups are left to their own buttons.
document.querySelectorAll('[data-tabs]').forEach((group) => {
  const own = (el) => el.closest('[data-tabs]') === group;
  const buttons = [...group.querySelectorAll('[data-tab]')].filter(own);
  const panels = [...group.querySelectorAll('[data-panel]')].filter(own);
  buttons.forEach((button) => {
    button.addEventListener('click', () => {
      buttons.forEach((b) => b.setAttribute('aria-selected', String(b === button)));
      panels.forEach((p) => { p.hidden = p.dataset.panel !== button.dataset.tab; });
    });
  });
});

// A search field filters the [data-filter-text] buttons of its list; a group with no match
// is hidden, and the empty message shows when nothing matches. When the selected item is
// filtered out, the first match is selected, so the panel never shows a hidden item.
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

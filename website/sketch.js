// Drawing on the start page: four homes, each with its own folder and the locked copies it keeps.
{
  const {homes, owner} = window.SKETCH;
  const me = homes.find(h => h.me).name;
  const folder = Object.fromEntries(homes.map(h => [h.name, h.own]));
  const s = document.getElementById("sv");
  const lock = (x, y, c) => `<g transform="translate(${x},${y})"><path d="M-4 -1 v-3 a4 4 0 0 1 8 0 v3" fill="none" stroke="${c}" stroke-width="1.8"/><rect x="-6" y="-1" width="12" height="9" rx="1.5" fill="${c}"/></g>`;
  const chip = (x, y, w, label, mine, copy) => {
    const fill = mine ? "var(--blue)" : "var(--bg)";
    const ink = mine ? "var(--onblue)" : "var(--ink)";
    const edge = copy && label === me ? "var(--blue)" : "var(--line)";
    return `<g><rect x="${x - w / 2}" y="${y}" width="${w}" height="28" rx="4" fill="${fill}" stroke="${edge}" stroke-width="${edge === "var(--blue)" ? 2 : 1}"/>` +
      (copy ? lock(x - w / 2 + 15, y + 11, label === me ? "var(--blue)" : "var(--mut)") : "") +
      `<text x="${copy ? x + 9 : x}" y="${y + 19}" text-anchor="middle" style="fill:${ink}">${copy ? owner[label] : label}</text></g>`;
  };
  const draw = () => {
    const W = s.clientWidth, H = s.clientHeight;
    if (!W || !H) return;
    const narrow = W < 560;
    const cols = narrow ? 2 : 4, rows = narrow ? 2 : 1;
    const cw = W / cols, rh = H / rows;
    const hs = Math.min(cw * 0.42, rh * (narrow ? 0.34 : 0.32), 96);
    const pos = homes.map((h, i) => {
      const c = i % cols, r = Math.floor(i / cols);
      return {x: cw * c + cw / 2, y: rh * r + (narrow ? 26 : rh * 0.16) + hs * 0.9};
    });
    let out = "";
    // routes of your photos: You -> Parents, You -> Anna
    if (!narrow) [1, 2].forEach(t => {
      const a = pos[0], b = pos[t];
      const x1 = a.x + hs * 0.3, y1 = a.y - hs * 0.75, x2 = b.x - hs * 0.2, y2 = b.y - hs * 0.8;
      const lift = narrow ? 18 : hs * (t === 1 ? 0.55 : 0.95);
      const cx = (x1 + x2) / 2, cy = Math.min(y1, y2) - lift;
      out += `<path d="M${x1} ${y1} Q${cx} ${cy} ${x2} ${y2}" fill="none" stroke="var(--blue)" stroke-width="2.5" stroke-dasharray="7 6" stroke-linecap="round"/>` +
        `<circle cx="${x2}" cy="${y2}" r="4.5" fill="var(--blue)"/>`;
    });
    homes.forEach((h, i) => {
      const {x, y} = pos[i];
      const w = hs, bh = hs * 0.62;
      const body = h.me ? "var(--blue)" : "var(--house)";
      const roof = h.me ? "#055a8c" : "var(--roof)";
      out += `<ellipse cx="${x}" cy="${y + 3}" rx="${w * 0.62}" ry="5" fill="var(--ink)" opacity=".1"/>` +
        `<rect x="${x - w / 2}" y="${y - bh}" width="${w}" height="${bh}" fill="${body}"/>` +
        `<rect x="${x + w / 2 - w * 0.18}" y="${y - bh}" width="${w * 0.18}" height="${bh}" fill="#000" opacity=".08"/>` +
        `<path d="M${x - w * 0.6} ${y - bh + 2} L${x} ${y - bh - w * 0.42} L${x + w * 0.6} ${y - bh + 2} Z" fill="${roof}"/>` +
        `<rect x="${x - w * 0.1}" y="${y - bh * 0.5}" width="${w * 0.2}" height="${bh * 0.5}" fill="#fff" opacity=".85"/>` +
        `<text class="name" x="${x}" y="${y + 26}" text-anchor="middle">${h.name}</text>`;
      const cwid = Math.min(cw - 12, 168);
      let cy = y + 40;
      out += chip(x, cy, cwid, h.own, h.me, false);
      h.holds.forEach(o => { cy += 34; out += chip(x, cy, cwid, o, false, true); });
    });
    s.setAttribute("viewBox", `0 0 ${W} ${H}`);
    s.innerHTML = out;
  };
  const ro = new ResizeObserver(draw);
  ro.observe(s);
  draw();
}

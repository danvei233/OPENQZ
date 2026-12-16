/** Layout fragments copied from Argus Replica.tsx, Processes.tsx and Performance.tsx. */
import {memo,useRef,useState} from 'react';
import {Icon} from './website/src/components/replica/icons';
import {useIsoLayoutEffect} from './website/src/components/replica/widgets';
import Curve from './website/src/components/replica/Curve';
import {SteadyCurve} from './website/src/components/replica/perfParts';
const IS_PROD=false, preloadPage=()=>{};
const pages: [Page, string, UiIcon][] = [
  ["processes", "进程", "processes"],
  ["performance", "性能", "pulse"],
  ["services", "服务", "services"],
  ["startup", "启动", "power"],
  ["connections", "连接", "globe"],
  ["history", "历史", "history"],
  ["components", "组件", "blocks"],
  ["settings", "设置", "settings"],
  ["about", "关于", "info"],
];
const Navigation = memo(function Navigation({
  page,
  side,
  open,
  onToggle,
  onPage,
}: {
  page: Page;
  side: boolean;
  open: boolean;
  onToggle: () => void;
  onPage: (page: Page) => void;
}) {
  const tabs = useRef<HTMLElement>(null);
  const [mark, setMark] = useState<{ at: number; moving: boolean } | null>(null);
  const placed = useRef(false);
  const layout = useRef("");
  useIsoLayoutEffect(() => {
    const el = tabs.current;
    if (!el) return;
    const place = (moving: boolean) => {
      const chosen = el.querySelector<HTMLElement>("button[aria-current]");
      if (!chosen) return;
      const at = side ? chosen.offsetTop + chosen.offsetHeight / 2 - 8 : chosen.offsetLeft + chosen.offsetWidth / 2 - 8;
      setMark((m) => (m && m.at === at ? m : { at, moving }));
    };
    const key = `${side}|${open}`;
    place(placed.current && layout.current === key);
    placed.current = true;
    layout.current = key;
    const observer = new ResizeObserver(() => place(false));
    observer.observe(el);
    return () => observer.disconnect();
  }, [page, side, open]);
  return (
    <div className="a-nav-pane">
      {side && (
        <button
          type="button"
          className="a-nav-toggle"
          aria-label={open ? "收起导航" : "展开导航"}
          title={open ? "收起导航" : "展开导航"}
          aria-expanded={open}
          onClick={onToggle}
        >
          <Icon name="menu" />
        </button>
      )}
      <nav className="a-nav a-nav-tabs" ref={tabs} aria-label="页面" role="tablist">
        {pages.map(([id, label, icon], i) => (
          <span key={id} style={{ display: "contents" }}>
            {/* Components, Settings and About sit apart at the end (layout.rs). */}
            {id === "components" && <span className="a-nav-spacer" />}
            <button
              type="button"
              role="tab"
              aria-selected={page === id}
              aria-current={page === id ? "page" : undefined}
              title={`${label}（Ctrl+${i + 1}）`}
              data-tour={"nav-" + id}
              data-i18n="nav"
              onPointerEnter={IS_PROD ? () => preloadPage(id) : undefined}
              onPointerDown={() => preloadPage(id)}
              onFocus={IS_PROD ? () => preloadPage(id) : undefined}
              onClick={() => onPage(id)}
            >
              <Icon name={icon} className="a-nav-icon" />
              <span className="a-nav-label" data-text={label} data-i18n="nav">
                <span data-i18n="nav">{label}</span>
              </span>
            </button>
          </span>
        ))}
        {mark && (
          <span
            className={"a-nav-mark" + (mark.moving ? " is-moving" : "")}
            style={{ transform: side ? `translateY(${mark.at}px)` : `translateX(${mark.at}px)` }}
            aria-hidden="true"
          />
        )}
      </nav>
    </div>
  );
});

function usePageBarFit(bar: { current: HTMLDivElement | null }, deps: unknown[]) {
  useIsoLayoutEffect(() => {
    const el = bar.current;
    if (!el) return;
    const fit = () => {
      const style = getComputedStyle(el);
      const room = el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
      const gap = parseFloat(style.columnGap) || 0;
      const parts = [...el.children] as HTMLElement[];
      // Layout widths (offsetWidth), unaffected by the desktop's scaling.
      const need = () => parts.reduce((sum, part) => sum + part.offsetWidth, 0) + gap * (parts.length - 1);
      el.classList.remove("is-icons", "is-wrapped");
      el.classList.add("is-measuring");
      let icons = false;
      let wrapped = false;
      if (need() > room + 0.5) {
        if (el.querySelector(".a-nav-pane")) {
          el.classList.add("is-icons");
          icons = true;
        }
        wrapped = need() > room + 0.5;
      }
      el.classList.remove("is-measuring");
      el.classList.toggle("is-icons", icons);
      el.classList.toggle("is-wrapped", wrapped);
    };
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(el);
    for (const part of el.children) observer.observe(part);
    return () => observer.disconnect();
  }, deps);
}

const STAT_MIN = 120;
const STAT_TIGHT = 112;
const STAT_GAP_X = 20;
const STATS_GAP = 28;
const SIDE_COLUMNS = 3;
const SPECS_MIN = 280;
function statsLayout(width: number, cpu: boolean, text: number, figures: number, specs: number) {
  const fit = (w: number, min: number) => Math.max(1, Math.floor((w + STAT_GAP_X) / (min * text + STAT_GAP_X)));
  const share = cpu ? (width - STATS_GAP) / 2 : ((width - STATS_GAP) * 1.1) / 2.1;
  const stacked = fit(share, STAT_MIN) < SIDE_COLUMNS;
  const statsWidth = stacked ? width : share;
  const rows = Math.ceil(figures / fit(statsWidth, STAT_TIGHT));
  const columns = rows > 1 ? Math.ceil(figures / rows) : Math.max(fit(statsWidth, STAT_MIN), figures);
  const specColumns = stacked ? Math.min(fit(width, SPECS_MIN), Math.max(1, Math.ceil(specs / 2))) : 1;
  return { stacked, columns, specColumns };
}
const lastStatsSize = { width: 1264, text: 1 };
function textScaleOf(el: HTMLElement) {
  const raw = el.closest<HTMLElement>(".argus-app")?.style.getPropertyValue("--a-text");
  const parsed = raw ? parseFloat(raw) : NaN;
  return parsed > 0 ? parsed : parseFloat(getComputedStyle(el).fontSize) / 13 || 1;
}
/** A figure: label, value, unit, a note under it, and an explanation on hover. */
type Figure = [string, ReactNode, string?, string?, string?];
function Stats({ figures, specs, cpu }: { figures: Figure[]; specs: [string, ReactNode][]; cpu?: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  // Reuse the last measured card content width and text scale so re-mounting avoids a second layout pass.
  const [size, setSize] = useState(() => ({ ...lastStatsSize }));
  useIsoLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => {
      const width = el.offsetWidth;
      if (!width) return;
      const text = textScaleOf(el);
      lastStatsSize.width = width;
      lastStatsSize.text = text;
      setSize((s) => (s.width === width && s.text === text ? s : { width, text }));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const layout = statsLayout(size.width, !!cpu, size.text, figures.length, specs.length);
  const list = (rows: [string, ReactNode][], key?: number) => (
    <dl className="a-specs" key={key}>
      {rows.map(([label, value]) => [<dt key={label + ":t"}>{label}</dt>, <dd key={label + ":d"}>{value}</dd>])}
    </dl>
  );
  // In reading order down each column, the columns as even as they go.
  const per = Math.ceil(specs.length / layout.specColumns);
  const columns = Array.from({ length: Math.ceil(specs.length / Math.max(1, per)) }, (_, i) => specs.slice(i * per, (i + 1) * per));
  return (
    <div ref={box} className={"a-stats" + (cpu ? " is-cpu" : "") + (layout.stacked ? " is-stacked" : "")}>
      <dl className="a-figures" style={{ gridTemplateColumns: `repeat(${layout.columns}, minmax(0, 1fr))` }}>
        {figures.map(([label, value, unit, note, hint]) => (
          <div key={label} title={hint}>
            <dt>{label}</dt>
            <dd>
              {value}
              {unit && <small>{unit}</small>}
            </dd>
            {note && <dd>{note}</dd>}
          </div>
        ))}
      </dl>
      {specs.length > 0 &&
        (columns.length > 1 ? (
          <div className="a-spec-columns" style={{ gridTemplateColumns: `repeat(${columns.length}, minmax(0, 1fr))` }}>
            {columns.map((rows, i) => list(rows, i))}
          </div>
        ) : (
          list(specs)
        ))}
    </div>
  );
}
function Head({ title, model, children }: { title: string; model?: string; children?: ReactNode }) {
  return (
    <header className="a-perf-head">
      <div className="a-perf-title">
        <h2>{title}</h2>
        {children}
      </div>
      {model && <span className="a-model">{model}</span>}
    </header>
  );
}

function Vitals({cards,curve,onOpen}){
  return (
    <div className="a-vitals" role="group" aria-label="系统概况">
      {cards.map((card) => {
        const open = `在“性能”中查看${card.name}`;
        return (
          <button
            key={card.id}
            type="button"
            className={"a-vital" + (card.id === "cpu" ? " is-cpu" : "")}
            style={{ "--c": card.color } as CSSProperties}
            onClick={() => onOpen(card.open ?? card.id)}
            aria-label={open}
            title={open}
          >
            {/* Under the curve, which keeps below them, as the app draws them. */}
            <span className="a-vital-scale" aria-hidden="true">
              {card.scale}
            </span>
            <span className="a-vital-plot">
              <Curve
                series={[{ values: card.values, color: card.color, fill: VITAL_FILL }]}
                max={card.max * VITAL_STRETCH}
                {...curve}
              />
            </span>
            <span className="a-vital-scrim" aria-hidden="true" />
            <span className="a-vital-tint" aria-hidden="true" />
            <span className="a-vital-name">{card.name}</span>
            <span className="a-figure" title={card.figureTip}>
              <b>{card.figure}</b>
              <small>{card.unit}</small>
            </span>
            <span className={"a-vital-readings" + (card.readings.length > 1 ? " is-split" : "")}>
              {card.readings.map((r, i) => (
                <span key={r.slice(-3)} title={card.tips[i]}>
                  {r}
                </span>
              ))}
            </span>
          </button>
        );
      })}
    </div>
  );
}
const VITAL_FILL = 0.2;
/**
 * The curve's scale tops out 20 px under the card's top, at its line, over
 * a plot 118 px high: the chart's own top is raised to leave the headroom.
 */
const VITAL_STRETCH = 118 / 98;


function Rail({listed,device,onDevice,curve}){const side=248, index=listed.findIndex(x=>x.id===device); return <nav className="a-rail" style={{'--side':side+'px'}} aria-label="设备"><span className="a-rail-mark" style={{transform:`translateY(${index*62}px)`}}/>{listed.map(item=><button key={item.id} type="button" className="a-rail-item" aria-current={device===item.id?'true':undefined} data-tour={'device-'+item.id} onClick={()=>onDevice(item.id)}><span className="a-rail-text"><b>{item.name}</b><span>{item.info}</span></span><span className="a-rail-chart" style={{'--c':item.color}}><SteadyCurve series={[{values:item.values,color:item.color}]} max={item.max} {...curve}/></span></button>)}</nav>}
export {pages,Navigation,usePageBarFit,Head,Stats,Vitals,Rail};
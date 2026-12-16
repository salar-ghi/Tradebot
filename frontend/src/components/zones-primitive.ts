import type {
  Coordinate,
  IPrimitivePaneRenderer,
  IPrimitivePaneView,
  ISeriesApi,
  ISeriesPrimitive,
  PrimitivePaneViewZOrder,
  SeriesAttachedParameter,
  SeriesType,
  Time,
} from "lightweight-charts";

export type ZoneRenderItem = {
  startTime: number;
  top: number;
  bottom: number;
  fillColor: string;
  borderColor: string;
  textColor?: string;
  label?: string;
  showLabel?: boolean;
};

class ZonesPaneRenderer implements IPrimitivePaneRenderer {
  private readonly getZones: () => readonly ZoneRenderItem[];
  private readonly getAttached: () => SeriesAttachedParameter<Time, SeriesType> | null;

  constructor(
    getZones: () => readonly ZoneRenderItem[],
    getAttached: () => SeriesAttachedParameter<Time, SeriesType> | null
  ) {
    this.getZones = getZones;
    this.getAttached = getAttached;
  }

  draw(target: Parameters<IPrimitivePaneRenderer["draw"]>[0]): void {
    const zones = this.getZones();
    const attached = this.getAttached();
    if (!zones.length || !attached) return;

    const { chart, series } = attached;
    const timeScale = chart.timeScale();
    const visibleRange = timeScale.getVisibleRange();

    target.useMediaCoordinateSpace(({ context, mediaSize }) => {
      context.save();
      context.font = "600 10px 'IBM Plex Sans', 'Segoe UI', sans-serif";
      context.textBaseline = "middle";

      for (const z of zones) {
        const yTop = series.priceToCoordinate(z.top);
        const yBot = series.priceToCoordinate(z.bottom);
        if (yTop === null || yBot === null) continue;

        let xStart = timeScale.timeToCoordinate(z.startTime as Time);
        if (xStart === null) {
          if (visibleRange && z.startTime < (visibleRange.from as number)) {
            xStart = 0 as Coordinate;
          } else {
            continue;
          }
        }

        const x1 = Math.max(0, xStart);
        const x2 = mediaSize.width;
        if (x2 <= x1) continue;

        const topPx = Math.min(yTop, yBot);
        const heightPx = Math.max(2, Math.abs(yBot - yTop));

        context.fillStyle = z.fillColor;
        context.fillRect(x1, topPx, x2 - x1, heightPx);

        context.strokeStyle = z.borderColor;
        context.lineWidth = 1;
        context.strokeRect(
          x1 + 0.5,
          topPx + 0.5,
          Math.max(0, x2 - x1 - 1),
          Math.max(1, heightPx - 1)
        );

        if (z.showLabel && z.label && z.textColor && heightPx >= 11 && x2 - x1 >= 36) {
          context.fillStyle = z.textColor;
          context.fillText(z.label, x1 + 6, topPx + heightPx / 2);
        }
      }

      context.restore();
    });
  }
}

class ZonesPaneView implements IPrimitivePaneView {
  private readonly paneRenderer: ZonesPaneRenderer;

  constructor(renderer: ZonesPaneRenderer) {
    this.paneRenderer = renderer;
  }

  zOrder(): PrimitivePaneViewZOrder {
    return "bottom";
  }

  renderer(): IPrimitivePaneRenderer {
    return this.paneRenderer;
  }
}

export class ZonesPrimitive implements ISeriesPrimitive<Time> {
  private attachedParams: SeriesAttachedParameter<Time, SeriesType> | null = null;
  private zones: ZoneRenderItem[] = [];
  private readonly views: readonly IPrimitivePaneView[];

  constructor() {
    const renderer = new ZonesPaneRenderer(
      () => this.zones,
      () => this.attachedParams
    );
    this.views = [new ZonesPaneView(renderer)];
  }

  attached(param: SeriesAttachedParameter<Time, SeriesType>): void {
    this.attachedParams = param;
  }

  detached(): void {
    this.attachedParams = null;
  }

  paneViews(): readonly IPrimitivePaneView[] {
    return this.views;
  }

  setZones(next: ZoneRenderItem[]): void {
    this.zones = next;
    this.attachedParams?.requestUpdate();
  }
}

export type CandlestickApi = ISeriesApi<"Candlestick", Time>;

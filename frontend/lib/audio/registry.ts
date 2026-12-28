/** 试听资源只在设置页按需加载。正式音频按场景增加独立 ID。 */
export interface Effect {
  src: string;
  variants?: readonly string[];
  channel: 'sfx' | 'ui';
  volume: number;
  cooldown: number;
  maxInstances: number;
}

export interface Track {
  src: string;
  volume: number;
  loop: boolean;
}

function auctionClip(name: string, volume: number, cooldown = 200, variants?: string[]): Effect {
  const path = (file: string) => `/audio/auction/${file}.wav`;
  return {src: path(name), variants: variants?.map(path), channel: 'sfx', volume, cooldown, maxInstances: 2};
}

export const effects = {
  'auction.scan': auctionClip('scan', 0.55),
  'auction.reveal': auctionClip('reveal', 0.48, 85),
  'auction.complete': auctionClip('complete', 0.36),
  'auction.rescan': auctionClip('rescan', 0.55),
  'auction.item': auctionClip('item', 0.65),
  'auction.intel': auctionClip('intel', 0.55),
  'auction.lot': auctionClip('lot', 0.65),
  'auction.round': auctionClip('round', 0.45),
  'auction.extra': auctionClip('extra', 0.5),
  'auction.bid': auctionClip('bid', 0.75, 160, ['bid-alt']),
  'auction.pass': auctionClip('pass', 0.6),
  'auction.tick': auctionClip('tick', 0.42, 450),
  'auction.urgent': auctionClip('urgent', 0.8, 450),
  'auction.sold': auctionClip('sold', 0.65),
  'auction.unsold': auctionClip('unsold', 0.55),
  'auction.cancelled': auctionClip('cancelled', 0.45),
  'preview.gavel': {src: '/audio/preview/tap.wav', channel: 'sfx', volume: 1, cooldown: 100, maxInstances: 3},
  'preview.click': {src: '/audio/preview/tap.wav', channel: 'ui', volume: 0.8, cooldown: 80, maxInstances: 2},
} satisfies Record<string, Effect>;

export const tracks = {
  'auction.warehouse': {src: '/audio/auction/warehouse.mp3', volume: 0.52, loop: true},
  'auction.night': {src: '/audio/auction/night-shift.mp3', volume: 0.52, loop: true},
  'preview.loop': {src: '/audio/preview/loop.mp3', volume: 1, loop: true},
} satisfies Record<string, Track>;

export type EffectId = keyof typeof effects;
export type TrackId = keyof typeof tracks;

// The other computers of a user. See ../README.md for the meaning of each
// message. The Go side is daemon/internal/protocol/device.go. Change both
// together.

import type { HostOS } from "./messages.ts";

type Empty = Record<string, never>;

/** "known" is one this daemon connects to, "allowed" one that may connect to it. */
export type DeviceSide = "known" | "allowed";

export interface Device {
  /** The fingerprint of the key its daemon proves itself with. */
  id: string;
  name: string;
  os?: HostOS;
  addedAt: string;
  /** About when it was last connected. */
  seenAt: string;
  connected: boolean;
  /** It is connected through a relay. */
  relayed?: boolean;
}

/** "idle" while nobody may come in: the daemon does not wait there then. */
export type RelayState = "off" | "idle" | "connecting" | "connected";

/** The relays at which this daemon waits for those that are in no network with it. */
export interface DeviceRelay {
  names: string[];
  state: RelayState;
  /** The daemon was started so, and `device.setRelay` does not change it. */
  set?: boolean;
}

export interface DeviceList {
  known: Device[];
  allowed: Device[];
  /** When the link that is good at the moment ends, or "". */
  linkUntil: string;
  /** A daemon that has no `device.setRelay` leaves it out. */
  relay: DeviceRelay;
}

/** A link that lets one device in, once. */
export interface DeviceLink {
  link: string;
  /** What `linkUntil` is as long as this link is the good one. */
  expiresAt: string;
  /** The link as a QR code: a text for each row, 1 for a dark module and 0 for a light one. Without the margin. */
  qr: string[];
}

export interface DeviceMethods {
  "device.list": { params: Empty; result: DeviceList };
  "device.link": { params: Empty; result: DeviceLink };
  "device.unlink": { params: { link: string }; result: Empty };
  "device.connect": { params: { link: string }; result: { device: Device } };
  "device.rename": { params: { deviceId: string; side: DeviceSide; name: string }; result: Empty };
  "device.remove": { params: { deviceId: string; side: DeviceSide }; result: Empty };
  "device.setRelay": { params: { on: boolean }; result: Empty };
}

export interface DeviceEvents {
  "device.changed": DeviceList;
  "device.joined": { device: Device };
}

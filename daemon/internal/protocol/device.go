package protocol

// Devices are an optional extension of v1. Its methods are among the
// capabilities in hello, for an app on the daemon's own machine only. A device
// is another computer of the same user. The daemons connect to each other, and
// each app only talks to its own daemon.
const (
	MethodDeviceList    = "device.list"
	MethodDeviceLink    = "device.link"
	MethodDeviceUnlink  = "device.unlink"
	MethodDeviceConnect = "device.connect"
	MethodDeviceRename  = "device.rename"
	MethodDeviceRemove  = "device.remove"

	EventDeviceChanged = "device.changed"
	EventDeviceJoined  = "device.joined"
)

var DeviceMethods = []string{
	MethodDeviceList, MethodDeviceLink, MethodDeviceUnlink, MethodDeviceConnect, MethodDeviceRename, MethodDeviceRemove,
}

// DeviceSide is one of the two lists of devices.
type DeviceSide string

const (
	// DeviceKnown are those that this daemon connects to.
	DeviceKnown DeviceSide = "known"
	// DeviceAllowed are those that may connect to this daemon. They have all
	// of this machine then.
	DeviceAllowed DeviceSide = "allowed"
)

type Device struct {
	// ID is the fingerprint of the key the device's daemon proves itself with.
	ID   string `json:"id"`
	Name string `json:"name"`
	// OS is left out when the device has not said it.
	OS      HostOS `json:"os,omitempty"`
	AddedAt string `json:"addedAt"`
	// SeenAt is about when it was last connected.
	SeenAt    string `json:"seenAt"`
	Connected bool   `json:"connected"`
}

type DeviceListResult struct {
	Known   []Device `json:"known"`
	Allowed []Device `json:"allowed"`
	// LinkUntil is when the link that is good at the moment ends, or "".
	LinkUntil string `json:"linkUntil"`
}

// DeviceLinkResult is a link that lets one device in, once.
type DeviceLinkResult struct {
	Link      string `json:"link"`
	ExpiresAt string `json:"expiresAt"`
	// QR has the link as a QR code: a text for each row, with 1 for a dark
	// module and 0 for a light one. The margin is not in it.
	QR []string `json:"qr"`
}

// DeviceLinkParams is the params of device.unlink and device.connect.
type DeviceLinkParams struct {
	Link string `json:"link"`
}

// DeviceResult is the result of device.connect and the data of device.joined.
type DeviceResult struct {
	Device Device `json:"device"`
}

type DeviceRenameParams struct {
	DeviceID string     `json:"deviceId"`
	Side     DeviceSide `json:"side"`
	Name     string     `json:"name"`
}

type DeviceRemoveParams struct {
	DeviceID string     `json:"deviceId"`
	Side     DeviceSide `json:"side"`
}

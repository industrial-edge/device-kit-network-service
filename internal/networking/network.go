/*
 * Copyright © Siemens 2020 - 2026. ALL RIGHTS RESERVED.
 * Licensed under the MIT license
 * See LICENSE file in the top-level directory
 */

package networking

import (
	"errors"
	"fmt"
	"net"
	v1 "networkservice/api/siemens_iedge_dmapi_v1"
	"networkservice/internal/networking/common"
	"networkservice/internal/networking/devicemanager"
	"networkservice/internal/networking/factory"
	"networkservice/internal/networking/gsm"
	log "networkservice/pkg/logger"
	"reflect"
	"strings"
	"sync"

	nm "github.com/Wifx/gonetworkmanager/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// Network interface that can perform
type Network interface {
	GetEthernetInterfaces() []*v1.Interface
	ArePreconditionsOk(newSettings *v1.NetworkSettings) (bool, error)
	Apply(newSettings []*v1.Interface) error
	GetInterfaceWithMac(mac string) *v1.Interface
	GetInterfaceWithLabel(Label string) *v1.Interface

	getDeviceWithMac(mac string) nm.DeviceWired
	getDeviceWithLabel(label string) nm.DeviceWired
	getMacWithInterfaceName(InterfaceName string) string
}

// NetworkConfigurator implements Network Interface.
type NetworkConfigurator struct {
	gnm             nm.NetworkManager
	gatewayManager  GatewayHelper
	gsmStatusReader *gsm.GSMStatusReader
	gsmStatusMu     sync.Mutex
}

// NewNetworkConfiguratorWithNM creates new NetworkConfigurator instance
func NewNetworkConfiguratorWithNM(networkManager nm.NetworkManager) *NetworkConfigurator {
	return &NetworkConfigurator{
		gnm:            networkManager,
		gatewayManager: NewGatewayManager(networkManager),
	}
}

//### PUBLIC FUNCTIONS

// GetInterfaceWithMac Returns All Ethernet typed interfaces on a device
func (nc *NetworkConfigurator) GetInterfaceWithMac(mac string) *v1.Interface {
	device := nc.getDeviceWithMac(mac)
	if device == nil {
		log.DEBUG("Device is not found: ", mac)
	}
	return DBusToProto(device)
}

// GetInterfaceWithLabel Returns All Ethernet typed interfaces on a device
func (nc *NetworkConfigurator) GetInterfaceWithLabel(Label string) *v1.Interface {
	device := nc.getDeviceWithLabel(Label)
	if device == nil {
		log.DEBUG("Device is not found: ", Label)
	}
	return DBusToProto(device)
}

// IsGatewayInterface checks if the interface with the given MAC address is the gateway interface.
func (nc *NetworkConfigurator) IsGatewayInterface(mac string) bool {
	devices := nc.getAllEthernetDevices()

	gatewayMAC := nc.findGatewayMAC(devices)
	log.TRACE("Identified gateway MAC: ", gatewayMAC)

	// Compare the gateway MAC with the input MAC.
	isGateway := strings.EqualFold(gatewayMAC, mac)
	log.TRACE("Device with MAC ", mac, " has gateway interface value: ", isGateway)

	return isGateway
}

// findGatewayMAC identifies the MAC address of the gateway interface with the lowest metric.
func (nc *NetworkConfigurator) findGatewayMAC(devices []nm.DeviceWired) string {
	log.TRACE("Starting findGatewayMAC: Identifying the gateway MAC with the lowest metric.")

	var lowestMetric uint8 = common.MaxMetricValue // Initialize with the highest possible metric value
	var gatewayMAC string

	for _, device := range devices {
		hwAddr, _ := device.GetPropertyHwAddress()
		log.TRACE("Processing device: MAC: ", hwAddr)

		mac, metric, err := nc.getDeviceGatewayIDAndMetric(device)
		if err != nil {
			log.TRACE("Error fetching gateway MAC and metric for device: MAC: ", hwAddr, " err: ", err)
			continue
		}
		log.TRACE("Device with MAC ", mac, " has metric value: ", metric)
		if metric < lowestMetric {
			log.TRACE("New lowest metric found: ", metric, " (previous: ", lowestMetric, "). Updating gateway MAC to ", mac)
			lowestMetric = metric
			gatewayMAC = mac
		}
	}

	log.TRACE("Identified gateway MAC: ", gatewayMAC)
	return gatewayMAC
}

func (nc *NetworkConfigurator) getDeviceGatewayIDAndMetric(device nm.Device) (string, uint8, error) {
	if device == nil {
		log.ERROR("getDeviceGatewayIDAndMetric: device is nil")
		return "", 0, fmt.Errorf("device is nil")
	}

	log.TRACE("getDeviceGatewayIDAndMetric: fetching active connection")
	conn, err := device.GetPropertyActiveConnection()
	if err != nil || conn == nil {
		if err != nil {
			log.ERROR("getDeviceGatewayIDAndMetric: no active connection err: ", err)
		} else {
			log.DEBUG("getDeviceGatewayIDAndMetric: no active connection")
		}
		return "", 0, fmt.Errorf("no active connection")
	}

	ipv4, err := conn.GetPropertyIP4Config()
	if err != nil || ipv4 == nil || reflect.ValueOf(ipv4).IsNil() {
		if err != nil {
			log.ERROR("getDeviceGatewayIDAndMetric: failed to get IPv4 config err: ", err)
		} else {
			log.DEBUG("getDeviceGatewayIDAndMetric: no IPv4 config")
		}
		return "", 0, fmt.Errorf("failed to get IPv4 configuration")
	}

	routeData, err := ipv4.GetPropertyRouteData()
	if err != nil {
		log.ERROR("getDeviceGatewayIDAndMetric: failed to get route data err: ", err)
		return "", 0, fmt.Errorf("failed to get route data")
	}
	if routeData == nil {
		log.DEBUG("getDeviceGatewayIDAndMetric: no route data")
		return "", 0, fmt.Errorf("failed to get route data")
	}
	return nc.inspectRoutesForGateway(device, routeData)
}

func (nc *NetworkConfigurator) inspectRoutesForGateway(device nm.Device, routeData []nm.IP4RouteData) (string, uint8, error) {
	for _, route := range routeData {
		log.TRACE("Inspecting route destination: ", route.Destination, " prefix: ", route.Prefix, " metric: ", route.Metric)
		if route.Destination == common.OutgoingRouteDestination && route.Prefix == common.OutgoingRoutePrefix {
			deviceType, _ := device.GetPropertyDeviceType()
			if deviceType == nm.NmDeviceTypeEthernet {
				wired, err := nm.NewDeviceWired(device.GetPath())
				if err != nil {
					return "", 0, err
				}
				mac, err := wired.GetPropertyHwAddress()
				if err != nil {
					return "", 0, err
				}
				return mac, route.Metric, nil
			}
			log.DEBUG("Gateway identified via non-Ethernet device, no MAC available, metric: ", route.Metric)
			return "", route.Metric, nil
		}
	}
	log.DEBUG("getDeviceGatewayIDAndMetric: no gateway route found")
	return "", 0, fmt.Errorf("no matching gateway route found")
}

// GetNetworkInterfaces returns all network interfaces (Ethernet and Modem) on the device.
func (nc *NetworkConfigurator) GetNetworkInterfaces() []*v1.Interface {

	log.TRACE("GetNetworkInterfaces: collecting all network interfaces.")
	devices := nc.getAllNetworkDevices()
	log.TRACE("Fetched ", len(devices), " devices: ", devices)

	// Collect all interfaces into a slice.
	var interfaces []*v1.Interface
	for _, device := range devices {
		deviceType, _ := device.GetPropertyDeviceType()
		log.TRACE("Processing device with type: ", deviceType, " path: ", device.GetPath())
		proto := DBusToProto(device)
		interfaces = append(interfaces, proto)
	}
	// Identify the gateway interface.
	gatewayInterface := nc.findGatewayInterface(devices, interfaces)
	if gatewayInterface != nil {
		log.TRACE("Gateway interface identified: ", gatewayInterface)
		gatewayInterface.GatewayInterface = true
	}
	log.DEBUG("Returning ", len(interfaces), " interfaces: ", interfaces)
	return interfaces
}

func (nc *NetworkConfigurator) findGatewayInterface(devices []nm.Device, interfaces []*v1.Interface) *v1.Interface {
	log.TRACE("Starting findGatewayInterface: Identifying gateway interface.")

	var lowestMetric uint8 = common.MaxMetricValue // Initialize with the highest possible metric value
	var gatewayInterface *v1.Interface

	for i, device := range devices {
		deviceInterface, _ := device.GetPropertyInterface()
		log.TRACE("Processing device at index: ", i, " device's interface name: ", deviceInterface)

		_, metric, err := nc.getDeviceGatewayIDAndMetric(device)
		if err != nil {
			log.TRACE("Error fetching gateway MAC and metric for device with device's interface name: ", deviceInterface, " err: ", err)
			continue
		}

		log.TRACE("Device with Interface: ", deviceInterface, " has metric: ", metric, " and Interface: ", deviceInterface)

		if metric < lowestMetric {
			log.TRACE("New lowest metric found: ", metric, " (previous: ", lowestMetric, "). Updating gateway interface.")
			lowestMetric = metric
			gatewayInterface = interfaces[i]
		}
	}

	log.TRACE("Identified Gateway interface: ", gatewayInterface)

	return gatewayInterface
}

// ArePreconditionsOk Checks all preconditions before applying any settings.
func (nc *NetworkConfigurator) ArePreconditionsOk(newSettings *v1.NetworkSettings) (bool, error) {
	return verify(newSettings, nc)
}

// Apply Applies given settings, if any error occures all Interfaces in system will be restored to original states.
func (nc *NetworkConfigurator) Apply(newSettings *v1.NetworkSettings) error {
	log.INFO("Request to apply new network settings...")

	var hasError bool

	existingIfaces := nc.GetNetworkInterfaces()

	// Create a new interface state handler for this Apply call.
	// A fresh handler is instantiated on each invocation to ensure
	// backup and restore operations are isolated per Apply execution.
	ifaceHandler := NewInterfaceStateHandler(nc.gnm, existingIfaces)

	if err := ifaceHandler.Backup(); err != nil {
		log.ERROR("Failed to backup existing interface states: ", err)
		return err
	}

	defer func() {
		if hasError {
			ifaceHandler.Restore()
		}
	}()

	newIfaces := newSettings.GetInterfaces()
	for _, iface := range newIfaces {

		// Skip unconfigured interfaces (e.g., disconnected Ethernet with no DHCP and no static IP).
		if !isInterfaceConfigured(iface) {
			log.TRACE("Skipping unconfigured interface: ", iface.GetInterfaceName(), " (no DHCP and no static IP)")
			continue
		}

		// For each interface supplied to this Apply call, create a new configurator instance
		// based on its type (Ethernet or GSM). Each configurator is created fresh for this
		// Apply invocation and is responsible for configuring its respective interface independently.
		configurator, err := NewInterfaceConfigurator(nc, iface)
		if err != nil {
			log.ERROR("Failed to init configurator: ", err)
			hasError = true
			return err
		}

		if err := configurator.Configure(); err != nil {
			log.ERROR("Failed to apply new settings:", err)
			hasError = true
			return err
		}
	}

	if err := nc.resetGateway(existingIfaces, newIfaces); err != nil {
		log.ERROR("Failed to reset gateway settings:", err)
		hasError = true
		return err
	}

	log.INFO("New network settings applied successfully.")
	return nil
}

func (nc *NetworkConfigurator) resetGateway(existingIfaces, newIfaces []*v1.Interface) error {
	deviceName := nc.findGatewayToReset(existingIfaces, newIfaces)
	if len(deviceName) == 0 {
		return nil
	}
	return nc.gatewayManager.Reset(deviceName)
}

func (nc *NetworkConfigurator) findGatewayToReset(existingIfaces, incomingIfaces []*v1.Interface) string {
	incomingGateway := nc.findGateway(incomingIfaces)
	if incomingGateway == nil {
		log.TRACE("No new gateway interface specified. No need to reset gateway settings.")
		return ""
	}

	existingGateway := nc.findGateway(existingIfaces)
	if existingGateway == nil {
		log.TRACE("No previous gateway interface found. No need to reset gateway settings.")
		return ""
	}

	if nc.isGatewayChanged(existingGateway, incomingGateway) {
		log.TRACE("Gateway interface changed. Need to reset gateway settings.")
		return existingGateway.GetInterfaceName()
	}

	log.TRACE("No changes to gateway interface detected. No need to reset gateway settings.")
	return ""
}

// For existing interfaces, assuming that there is maximum one gateway interface.
// Although unlikely, if multiple gateway interfaces do exist, only the first one found will be returned.
// For incoming interfaces, if multiple interfaces are marked as gateway, the validation should catch it before.
func (nc *NetworkConfigurator) findGateway(ifaces []*v1.Interface) *v1.Interface {
	for _, iface := range ifaces {
		if iface.GetGatewayInterface() {
			return iface
		}
	}
	return nil
}

func (nc *NetworkConfigurator) isGatewayChanged(existingGateway, incomingGateway *v1.Interface) bool {
	existingGatewayIsGSM := isGSMInterface(existingGateway)
	incomingGatewayIsGSM := isGSMInterface(incomingGateway)

	if existingGatewayIsGSM && incomingGatewayIsGSM {
		log.TRACE("Both existing and incoming gateway interfaces are GSM. Comparing GSM settings to determine if gateway has changed...")
		return !gsmInterfaceMatches(existingGateway, incomingGateway)
	} else if !existingGatewayIsGSM && !incomingGatewayIsGSM {
		log.TRACE("Both existing and incoming gateway interfaces are Ethernet. Comparing Ethernet settings to determine if gateway has changed...")
		return !ethernetInterfaceMatches(existingGateway, incomingGateway)
	} else {
		log.TRACE("Existing and incoming gateway interfaces are of different types. Gateway has changed.")
		return true
	}
}

func (nc *NetworkConfigurator) restoreEthernetConnection(backup nm.ConnectionSettings) error {
	var mac net.HardwareAddr
	mac = backup[common.EthernetType][common.MACAddressKey].([]byte)

	err := nc.addConnection(mac.String(), backup)
	if err != nil {
		log.ERROR("restoreEthernetConnection failed for mac: ", mac)
		return err
	} else {
		log.DEBUG("restoreEthernetConnection success for mac: ", mac)
		return nil
	}
}

func (nc *NetworkConfigurator) CreateConnection(newSettings *v1.ConnectionSettings) error {
	connType := newSettings.ConnectionType
	conn := factory.ConnectionFactory(connType, nc.gnm)
	if conn == nil {
		log.ERROR("Unsupported connection type: ", connType)
		return fmt.Errorf("unsupported connection type: %v", connType)
	}
	return conn.CreateConnection(newSettings)
}

func (nc *NetworkConfigurator) RemoveConnection(newSettings *v1.ConnectionSettings) error {
	connType := newSettings.ConnectionType
	conn := factory.ConnectionFactory(connType, nc.gnm)
	if conn == nil {
		log.ERROR("Unsupported connection type: ", connType)
		return fmt.Errorf("unsupported connection type: %v", connType)
	}
	return conn.RemoveConnection(newSettings)
}

// GetInterfaceStatus returns runtime status of a GSM/LTE/4G interface.
// It returns an error if the interface is not a GSM/LTE/4G interface or if there is an issue retrieving the status.
func (nc *NetworkConfigurator) GetInterfaceStatus(interfaceName string) (*v1.ConnectionStatus, error) {

	if interfaceName == "" {
		return nil, status.Errorf(codes.InvalidArgument, "interface name is required")
	}

	device, err := nc.getDeviceByInterfaceName(interfaceName)
	if err != nil {
		log.ERROR("Failed to get device for interface ", interfaceName, ": ", err)
		return nil, err
	}
	if !isDeviceSupported(device) {
		return nil, status.Errorf(codes.InvalidArgument, "device type is not supported for interface: %s", interfaceName)
	}

	gsmHealthStatus, err := nc.getOrCreateGSMStatusReader()
	if err != nil {
		log.ERROR("Failed to create ModemManager client: ", err)
		return nil, err
	}

	cellularStatus, err := gsmHealthStatus.ReadStatus(device)
	if err != nil {
		log.ERROR("Failed to read cellular status for interface ", interfaceName, ": ", err)
		return nil, err
	}

	return cellularStatus, nil
}

func (nc *NetworkConfigurator) getOrCreateGSMStatusReader() (*gsm.GSMStatusReader, error) {
	nc.gsmStatusMu.Lock()
	defer nc.gsmStatusMu.Unlock()

	if nc.gsmStatusReader != nil {
		return nc.gsmStatusReader, nil
	}

	modemManager, err := gsm.NewGSMModemManager()
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "ModemManager: %v", err)
	}

	nc.gsmStatusReader = gsm.NewGSMStatusReader(modemManager)
	return nc.gsmStatusReader, nil
}

// getDeviceByInterfaceName returns the device corresponding to the given interface name.
// It returns an error if the device is not found or if there is an issue retrieving the device.
func (nc *NetworkConfigurator) getDeviceByInterfaceName(ifname string) (nm.Device, error) {
	if nc.gnm == nil {
		return nil, status.Error(codes.Unavailable, "NetworkManager client is nil")
	}

	deviceManager := devicemanager.NewDeviceManager(nc.gnm)
	devicesMap, err := deviceManager.GetAvailableDevicesMap()
	if err != nil {
		log.ERROR("Failed to get available devices map: ", err)
		return nil, err
	}

	matchingDevice, exists := devicesMap[ifname]
	if !exists {
		log.WARN("Device not found: ", ifname)
		return nil, status.Errorf(codes.NotFound, "no device found for interface: %s", ifname)
	}

	return matchingDevice, nil
}

//### PRIVATE functions
//#####################

func (nc *NetworkConfigurator) getDeviceWithMac(mac string) nm.DeviceWired {
	var retVal nm.DeviceWired
	for _, device := range nc.getAllEthernetDevices() {
		hw, _ := device.GetPropertyHwAddress()
		if strings.ToUpper(hw) == strings.ToUpper(mac) {
			retVal = device

		}
	}
	if retVal == nil {
		log.DEBUG("getDeviceWithMac Device does not exist: ", mac)
	}
	return retVal
}

// getDeviceWithLabel returns a device which has a label match with input parameter
func (nc *NetworkConfigurator) getDeviceWithLabel(label string) nm.DeviceWired {
	expectedInterface := getInterfaceForLabel(label)

	for _, device := range nc.getAllEthernetDevices() {
		interfaceName, _ := device.GetPropertyInterface()

		if strings.ToUpper(expectedInterface) == strings.ToUpper(interfaceName) {
			log.TRACE("getDeviceWithLabel Device Found for the label: ", label)
			return device
		}
	}

	log.DEBUG("getDeviceWithLabel Device does not exist for: ", label)
	return nil
}

// getAllEthernetDevices retrieves all Ethernet devices available on the system
// by querying the NetworkManager and filtering the devices by type.
func (nc *NetworkConfigurator) getAllEthernetDevices() []nm.DeviceWired {

	var foundEthernetDevices []nm.DeviceWired

	list, _ := nc.gnm.GetDevices()

	for _, device := range list {
		if device == nil {
			log.TRACE("Skipping nil device from NetworkManager")
			continue
		}
		deviceType, err := device.GetPropertyDeviceType()
		if err != nil {
			log.ERROR("Error getting device type: ", err)
			continue
		}
		if deviceType == nm.NmDeviceTypeEthernet {
			wired, err := nm.NewDeviceWired(device.GetPath())
			if err != nil {
				log.ERROR("Error creating DeviceWired: ", err)
				continue
			}
			foundEthernetDevices = append(foundEthernetDevices, wired)
		}
	}
	return foundEthernetDevices
}

// getAllNetworkDevices retrieves all supported network devices from NetworkManager.
// It returns Ethernet devices as wired devices and Modem (GSM/LTE) devices as generic devices
func (nc *NetworkConfigurator) getAllNetworkDevices() []nm.Device {
	var foundNetworkDevices []nm.Device
	list, err := nc.gnm.GetDevices()
	if err != nil {
		log.ERROR("Failed to get devices: ", err)
		return nil
	}
	for _, device := range list {
		if device == nil {
			log.TRACE("Skipping nil device from NetworkManager")
			continue
		}
		deviceType, err := device.GetPropertyDeviceType()
		if err != nil {
			log.ERROR("Error getting device type: ", err)
			continue
		}
		if deviceType == nm.NmDeviceTypeEthernet || deviceType == nm.NmDeviceTypeModem {
			log.DEBUG("Found supported device type: ", deviceType)
			foundNetworkDevices = append(foundNetworkDevices, device)
		}
	}
	return foundNetworkDevices
}

// getDeviceBy retrieves the Ethernet device based on the provided protoData,
// either by MAC address or by label.
func (nc *NetworkConfigurator) getDeviceBy(protoData *v1.Interface) (nm.DeviceWired, error) {
	if protoData.MacAddress != "" {
		return nc.getDeviceWithMac(strings.ToUpper(protoData.MacAddress)), nil
	} else if protoData.Label != "" {
		return nc.getDeviceWithLabel(protoData.Label), nil
	}
	return nil, errors.New("error, Mac address or Interface name should be entered")
}

// prepareSettings prepares the connection settings based on the provided protoData
// and the Ethernet device.
func (nc *NetworkConfigurator) prepareSettings(protoData *v1.Interface, device nm.DeviceWired) (nm.ConnectionSettings, error) {
	deviceName, err := device.GetPropertyInterface()
	if err != nil {
		log.ERROR("Failed to get device interface name: ", err)
		return nil, err
	}
	if protoData.DHCP == common.Enabled {
		offered := dhcpProvidedDNS(device)
		dnsConfig := protoData.GetDNSConfig()
		dnsMatchesDHCP := isDHCPProvidedDNS(dnsConfig, offered)
		log.DEBUG("DNS check for ", deviceName, ": offered=", offered, " submitted=", dnsConfig.GetPrimaryDNS(), "/", dnsConfig.GetSecondaryDNS(), " dnsMatchesDHCP=", dnsMatchesDHCP)
		if dnsMatchesDHCP {
			protoData = proto.Clone(protoData).(*v1.Interface)
			protoData.DNSConfig = nil
		}
	}
	return newSettingsFromProto(protoData, deviceName), nil
}

// getAllConnections retrieves all saved NetworkManager connections.
func (nc *NetworkConfigurator) getAllConnections() ([]nm.Connection, error) {
	settings, err := nm.NewSettings()
	if err != nil {
		log.ERROR("Failed to create settings manager: ", err)
		return nil, err
	}

	// List all saved NM connections
	connections, err := settings.ListConnections()
	if err != nil {
		log.ERROR("Failed to list connections: ", err)
		return nil, err
	}

	return connections, err
}

// updateConnections updates the connections for the given Ethernet device
// by deleting old connections and adding the new settings.
func (nc *NetworkConfigurator) updateConnections(device nm.DeviceWired, settings nm.ConnectionSettings) error {
	connections := listConnections(device)

	if err := nc.deleteOldConnections(connections); err != nil {
		return err
	}

	mac, err := device.GetPropertyHwAddress()
	if err != nil {
		log.ERROR("Failed to get MAC address of device: ", err)
		return err
	}

	return nc.addConnection(strings.ToUpper(mac), settings)
}

// setMACAddressInBackup ensures that the MAC address is set in the backup.
// If the MAC address is not already present in the backup, it retrieves the permanent hardware address
// from the wired device, parses it into a MAC address, and sets it in the backup.
// This is necessary to correctly restore the connection settings if needed.
func setMACAddressInBackup(backup nm.ConnectionSettings, wired nm.DeviceWired) error {
	if backup[common.EthernetType][common.MACAddressKey] == nil {
		retValue, _ := wired.GetPropertyPermHwAddress()
		macAddr, err := net.ParseMAC(retValue)
		if err == nil {
			backup[common.EthernetType][common.MACAddressKey] = []uint8(macAddr)
			return nil
		} else {
			return err
		}
	}
	return nil
}

// addConnection adds a new connection with the provided settings to the Ethernet device
// identified by the given MAC address.
func (nc *NetworkConfigurator) addConnection(mac string, settings nm.ConnectionSettings) error {
	device := nc.getDeviceWithMac(mac)
	settingsM, _ := nm.NewSettings()
	conn, err := settingsM.AddConnection(settings)
	if err == nil {
		log.DEBUG("settings applied for device ", mac, " successfully")
		log.DEBUG("connection with Path: ", conn.GetPath(), " has been successfully added")
		_, aErr := nc.gnm.ActivateConnection(conn, device, nil)
		if aErr != nil {
			log.ERROR("configuration applied,but could not activated since: ", aErr)
		} else {
			log.INFO("Ethernet connection activated successfully for device ", mac)
		}
	} else {
		log.ERROR("Failed to add connection for device ", mac, ": ", err)
	}
	return err
}

// deleteOldConnections deletes all old connections from the provided list of connections.
func (nc *NetworkConfigurator) deleteOldConnections(connections []nm.Connection) error {
	for _, connection := range connections {
		if err := connection.Delete(); err != nil {
			log.ERROR("Failed to delete connection with Path: ", connection.GetPath(), ", error: ", err)
			return err
		}
		log.TRACE("Connection with Path: ", connection.GetPath(), " has been successfully deleted")
	}
	return nil
}

func isDeviceSupported(device nm.Device) bool {
	deviceType, err := device.GetPropertyDeviceType()
	if err != nil {
		log.ERROR("Failed to get device type: ", err)
		return false
	}
	return gsm.IsSupport(deviceType)
}

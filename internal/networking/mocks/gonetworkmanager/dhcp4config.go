/*
 * Copyright © Siemens 2026 - 2026. ALL RIGHTS RESERVED.
 * Licensed under the MIT license
 * See LICENSE file in the top-level directory
 */

package gonetworkmanager

import (
	nm "github.com/Wifx/gonetworkmanager/v2"
	"github.com/stretchr/testify/mock"
)

type MockDHCP4Config struct {
	mock.Mock
}

func (m *MockDHCP4Config) GetPropertyOptions() (nm.DHCP4Options, error) {
	args := m.Called()
	options, _ := args.Get(0).(nm.DHCP4Options)
	return options, args.Error(1)
}

func (m *MockDHCP4Config) MarshalJSON() ([]byte, error) {
	args := m.Called()
	data, _ := args.Get(0).([]byte)
	return data, args.Error(1)
}

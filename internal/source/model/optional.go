/*
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package model

import "encoding/json"

// Optional is a field of a PATCH body. It tells apart the three things a client can do with a field: leave it
// out (Set is false), send null (Set and Null are true), or send a value (Set is true, Null is false, and Value
// holds it). A pointer cannot do this, because a missing field and null both leave it nil.
type Optional[T any] struct {
	// Set is true when the field was in the body, as null or as a value.
	Set bool
	// Null is true when the field was sent as null.
	Null bool
	// Value is the value sent. It is the zero value when the field was left out or sent as null.
	Value T
}

// UnmarshalJSON records that the field was sent and reads its value. encoding/json calls it only for a key that
// is in the body, so a field that was left out keeps Set false.
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Null = true
		return nil
	}
	return json.Unmarshal(data, &o.Value)
}

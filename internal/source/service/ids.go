/*
 * Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

package service

import "github.com/google/uuid"

// uuidLength is the length of a UUID in its 8-4-4-4-12 form, the only form CDS accepts and stores.
const uuidLength = 36

// canonicalUUID is the one check every source-related ID goes through: the sourceId path parameter,
// ?source= on the profile API, and transformation_id on POST and PATCH /sources. It returns the ID in its
// canonical lowercase form, so an uppercase UUID is accepted and stored lowercase, and false when the ID is
// not a UUID. uuid.Parse alone also accepts the {...}, urn:uuid: and hyphen-less forms; the length check
// rejects them, so an ID always matches the form it is stored and returned in.
func canonicalUUID(raw string) (string, bool) {
	if len(raw) != uuidLength {
		return "", false
	}
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return "", false
	}
	return parsed.String(), true
}

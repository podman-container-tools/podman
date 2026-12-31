// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

// Default is the default formats registry.
//
// NOTE: format "duration" is wired by default onto "duration-human".
var Default Registry //nolint:gochecknoglobals // package-level default registry, by design

// JSONSchema2020Registry is the format registry with JSONSchema draft 2020 formats (e.g. duration is an iso8601 duration).
var JSONSchema2020Registry Registry //nolint:gochecknoglobals // package-level default registry, by design

func init() { //nolint:gochecknoinits // registers all default string formats in the registry
	// register formats in the default registry:
	//   - byte
	//   - creditcard
	//   - email
	//   - hexcolor
	//   - hostname
	//   - ipv4
	//   - ipv6
	//   - cidr
	//   - isbn
	//   - isbn10
	//   - isbn13
	//   - mac
	//   - password
	//   - rgbcolor
	//   - ssn
	//   - uri
	//   - uuid
	//   - uuid3
	//   - uuid4
	//   - uuid5
	//   - uuid7
	//   - ulid
	//   - date, date-time
	//   - duration, duration-human, duration-iso8601
	//   - bsonobjectid, with the aliases objectid and ObjectId
	//   - currency, country
	//   - binary
	//
	// and the number formats:
	//   - bigint (integer)
	//   - bigfloat (number)
	def := &defaultFormats{normalizeName: DefaultNameNormalizer}

	def.Add("uri", new(URI("")), isRequestURI)
	def.Add("email", new(Email("")), IsEmail)
	def.Add("hostname", new(Hostname("")), IsHostname)
	def.Add("ipv4", new(IPv4("")), isIPv4)
	def.Add("ipv6", new(IPv6("")), isIPv6)
	def.Add("cidr", new(CIDR("")), isCIDR)
	def.Add("mac", new(MAC("")), isMAC)
	def.Add("uuid", new(UUID("")), IsUUID)
	def.Add("uuid3", new(UUID3("")), IsUUID3)
	def.Add("uuid4", new(UUID4("")), IsUUID4)
	def.Add("uuid5", new(UUID5("")), IsUUID5)
	def.Add("uuid7", new(UUID7("")), IsUUID7)
	def.Add("isbn", new(ISBN("")), func(str string) bool { return isISBN10(str) || isISBN13(str) })
	def.Add("isbn10", new(ISBN10("")), isISBN10)
	def.Add("isbn13", new(ISBN13("")), isISBN13)
	def.Add("creditcard", new(CreditCard("")), isCreditCard)
	def.Add("ssn", new(SSN("")), isSSN)
	def.Add("hexcolor", new(HexColor("")), isHexcolor)
	def.Add("rgbcolor", new(RGBColor("")), isRGBcolor)
	def.Add("byte", new(Base64([]byte(nil))), isBase64)
	def.Add("binary", new(Binary(nil)), func(_ string) bool { return true }) // any sequence of octets
	def.Add("password", new(Password("")), func(_ string) bool { return true })
	def.Add("date", new(Date{}), IsDate)
	def.Add("date-time", new(DateTime{}), IsDateTime)
	def.Add("duration", new(Duration(0)), IsDuration)
	def.Add("duration-human", new(Duration(0)), IsDuration)
	def.Add("duration-iso8601", new(DurationISO8601(0)), IsDurationISO8601)
	def.Add("bsonobjectid", new(ObjectId), IsBSONObjectID)
	def.Add("objectid", new(ObjectId), IsBSONObjectID)
	def.Add("ObjectId", new(ObjectId), IsBSONObjectID) // names are case-sensitive
	def.Add("ulid", new(ULID{}), IsULID)
	def.Add("currency", new(Currency{}), IsCurrency)
	def.Add("country", new(Country{}), IsCountry)

	for _, err := range []error{
		def.AddNumber(swaggerInteger, "bigint", new(BigInt), IsBigInt),
		def.AddNumber(swaggerNumber, "bigfloat", new(BigFloat), IsBigFloat),
	} {
		if err != nil {
			panic(err) // a defect of this package
		}
	}

	JSONSchema2020Registry = NewSeededFormats(def.data, JSONSchema2020Normalizer)

	Default = def
}

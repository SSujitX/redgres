package release

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// CompatibilityPolicyRevision is the release-owned policy identity recorded in
// install/adoption reports. It does not change backup-manifest parse.
const CompatibilityPolicyRevision = "2"

// PostgreSQLMajors are the supported majors, the newest first. A fresh installation gets
// the first one.
var PostgreSQLMajors = []int{19, 18, 17}

// redisSeries are the supported series of Redis, the newest first. A fresh installation
// gets the first one. The makers of Redis end 8.8 on 29 January 2027, so it is only there
// for servers that have it.
var redisSeries = []string{"8.12", "8.8", "8.2"}

// NewestRedis is the series that reads the dumps of every other one.
const NewestRedis = "8.12"

// redisImages are what the installer takes, see deploy/lib/pins.sh. A test compares them.
var redisImages = map[string]string{
	"8.12": "redis:8.12.2@sha256:1a83f8503a70bf0197c8a1dbf96a12ade5954714e9170955cc6e9159431b7a71",
	"8.8":  "redis:8.8.6@sha256:ef1f11f58200523aa62f1838b1e8021d13f3a451dfaafc18623e9ba21008bbf4",
	"8.2":  "redis:8.2.13@sha256:af882a19a8c1a631440473ac3442aa399d0c3440a8f2634e74f3e8926d8038a8",
}

// RedisImage is the image of a supported series that this release was tested with, or
// empty. It is named by its digest, so nobody can put another one in its place.
func RedisImage(series string) string { return redisImages[series] }

// redisSafe is the first version of each series without a hole that the makers of Redis have
// closed. Change it with the image when the notes of a version say SECURITY.
var redisSafe = map[string]string{"8.12": "8.12.2", "8.8": "8.8.6", "8.2": "8.2.13"}

// RedisHasHoles reports whether the makers of Redis have closed a hole that this version
// still has. It knows only supported series.
func RedisHasHoles(version string) bool {
	series, err := RedisSeriesFromVersion(version)
	return err == nil && redisSafe[series] != "" && NewerRedis(redisSafe[series], version)
}

// NewerRedis compares versions such as 8.12.2, number by number: 8.12 is newer than 8.8.
// What is not a version is never newer.
func NewerRedis(a, b string) bool {
	x, y := redisNumbers(a), redisNumbers(b)
	return x != nil && y != nil && slices.Compare(x, y) > 0
}

func redisNumbers(version string) []int {
	if _, err := RedisSeriesFromVersion(version); err != nil {
		return nil
	}
	var numbers []int
	for part := range strings.SplitSeq(version, ".") {
		n, _ := strconv.Atoi(part)
		numbers = append(numbers, n)
	}
	return numbers
}

// RedisImageVersion returns the version in the name of an image such as
// redis:8.12.2@sha256:… or empty when it is not one of a supported series.
func RedisImageVersion(image string) string {
	name, _, _ := strings.Cut(image, "@")
	version, ok := strings.CutPrefix(name, "redis:")
	if series, err := RedisSeriesFromVersion(version); !ok || err != nil || !SupportedRedisSeries(series) {
		return ""
	}
	return version
}

// Skippable live-test images of PostgreSQL (COMPATIBILITY.md §8), as ci.yml has them. Not
// §6 and not production support: a server gets PostgreSQL as a package.
var LiveTestPostgres = map[int]string{
	19: "postgres:19.0@sha256:a3b48114862b375a73475637947e96ac529f8833eb805f85e9b3c7257e5f03e8",
	18: "postgres:18.7@sha256:5bf055c7e002b432aea71501b03b09c53097f68e4456a87529efb48637fae579",
	17: "postgres:17.12@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57",
}

// PgBouncerProbeSQL is the host-native observation probe (ADR-002). There is
// no release-owned PgBouncer image pin or version allow-list.
const PgBouncerProbeSQL = "SHOW VERSION"

var errUnsupported = errors.New("unsupported version")

func ParseExpectedPostgreSQLMajor(raw string) (int, error) {
	for _, major := range PostgreSQLMajors {
		if raw == strconv.Itoa(major) {
			return major, nil
		}
	}
	return 0, errUnsupported
}

func ParseExpectedRedisSeries(raw string) (string, error) {
	if !SupportedRedisSeries(raw) {
		return "", errUnsupported
	}
	return raw, nil
}

func SupportedPostgreSQLMajor(major int) bool { return slices.Contains(PostgreSQLMajors, major) }

func SupportedRedisSeries(series string) bool { return slices.Contains(redisSeries, series) }

func PostgreSQLMajorFromVersionNum(versionNum int) (int, bool) {
	if versionNum <= 0 {
		return 0, false
	}
	return versionNum / 10000, true
}

func RedisSeriesFromVersion(redisVersion string) (string, error) {
	parts := strings.Split(redisVersion, ".")
	if len(parts) != 3 {
		return "", errUnsupported
	}
	for _, part := range parts {
		if part == "" {
			return "", errUnsupported
		}
		if _, err := strconv.Atoi(part); err != nil {
			return "", errUnsupported
		}
	}
	return parts[0] + "." + parts[1], nil
}

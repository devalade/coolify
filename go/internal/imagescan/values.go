package imagescan

import "strconv"

func e21Itoa(value int) string {
	return strconv.Itoa(value)
}

func e21Itoa64(value int64) string {
	return strconv.FormatInt(value, 10)
}

func e21FormatFloat(value float64) string {
	return strconv.FormatFloat(value, 'g', -1, 64)
}

package trip

import (
	"errors"
	"math"
	"time"
)

func (c Coordinates) Validate() error {
	if math.IsNaN(c.Latitude) || c.Latitude < -90 || c.Latitude > 90 {
		return errors.New("широта должна быть от -90 до 90")
	}
	if math.IsNaN(c.Longitude) || c.Longitude < -180 || c.Longitude > 180 {
		return errors.New("долгота должна быть от -180 до 180")
	}
	return nil
}

func ValidateRecordedAt(recordedAt, now time.Time) error {
	if recordedAt.IsZero() {
		return errors.New("recorded_at обязателен")
	}
	if recordedAt.After(now.Add(time.Minute)) {
		return errors.New("recorded_at не может быть больше текущего времени более чем на минуту")
	}
	return nil
}

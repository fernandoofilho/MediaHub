package config

import "strings"

func ValidatePassword(username, password string) error {
	if len([]rune(password)) < 10 || len(password) > 72 {
		return ErrWeakPassword
	}
	if strings.EqualFold(username, password) {
		return ErrSamePassword
	}
	return nil
}

package model

import "fmt"

const (
	CloudMonthlyUSD  = 7
	CloudYearlyUSD   = 49
	CloudTrialDays   = 30
	CloudBackupGB    = 50
	CloudLockDays    = 14
	CloudReplacesUSD = 80
)

func CloudYearlyRegularUSD() int {
	return CloudMonthlyUSD * 12
}

func CloudYearlySaveUSD() int {
	return CloudYearlyRegularUSD() - CloudYearlyUSD
}

func CloudMonthlyEquiv() string {
	return fmt.Sprintf("$%.2f", float64(CloudYearlyUSD)/12)
}

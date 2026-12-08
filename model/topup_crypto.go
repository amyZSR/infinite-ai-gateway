package model

import "github.com/QuantumNous/new-api/common"

// Stablecoin top-ups (PaymentProviderEpayCrypto) are matched by their gateway
// to an exact on-chain amount. Unpaid ones are counted to cap how many a user
// keeps open, and marked expired once their gateway order has lapsed.

// payableAfterExpiry reports whether an expired top-up may still be
// completed. Only stablecoin orders qualify: their gateway confirms the
// transfer on chain before it calls back, and an operator completes one only
// after checking the chain, so a late payment is money already received.
func (topUp *TopUp) payableAfterExpiry() bool {
	return topUp.PaymentProvider == PaymentProviderEpayCrypto && topUp.Status == common.TopUpStatusExpired
}

// CountRecentUnpaidCryptoTopUps counts the user's pending stablecoin top-ups
// created at or after since.
func CountRecentUnpaidCryptoTopUps(userId int, since int64) (int64, error) {
	var count int64
	err := DB.Model(&TopUp{}).
		Where("user_id = ? AND payment_provider = ? AND status = ? AND create_time >= ?",
			userId, PaymentProviderEpayCrypto, common.TopUpStatusPending, since).
		Count(&count).Error
	return count, err
}

// ExpireUnpaidCryptoTopUps marks pending stablecoin top-ups created before the
// given time as expired and returns how many it changed. A callback that is
// settling one of them at the same moment holds its row lock, and the update
// skips the row once that callback has completed it.
func ExpireUnpaidCryptoTopUps(before int64) (int64, error) {
	result := DB.Model(&TopUp{}).
		Where("payment_provider = ? AND status = ? AND create_time < ?",
			PaymentProviderEpayCrypto, common.TopUpStatusPending, before).
		Update("status", common.TopUpStatusExpired)
	return result.RowsAffected, result.Error
}

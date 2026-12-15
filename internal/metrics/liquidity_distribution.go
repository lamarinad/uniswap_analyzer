// Метрика 25 "Изменение распределения ликвидности"
// Куда за период ушли добавления и изъятия: в полосу вокруг текущей цены или мимо нее
// Событие рядом с ценой, если диапазон позиции задевает полосу. Иначе оно далеко: позиция целиком дороже полосы или целиком дешевле
// Сумма двух корзин — это чистый поток из пункта 11

package metrics

// LiquidityDistribution делит поток на две корзины по тикам полосы [bandLow, bandHigh]
func LiquidityDistribution(changes []LiquidityChange, bandLow, bandHigh int32, ethPriceUSDC float64) (near, far LiquidityFlow) {
	var nearChanges, farChanges []LiquidityChange
	for _, c := range changes {
		if c.TickLower <= bandHigh && c.TickUpper > bandLow {
			nearChanges = append(nearChanges, c)
		} else {
			farChanges = append(farChanges, c)
		}
	}
	return NetLiquidityFlow(nearChanges, ethPriceUSDC), NetLiquidityFlow(farChanges, ethPriceUSDC)
}

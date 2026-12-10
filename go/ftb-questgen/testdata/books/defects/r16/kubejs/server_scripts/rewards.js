// one correct handler (id is the first argument) + one bound to the wrong event name
FTBQuestsEvents.customReward('4545454545454545', event => {
	event.player.give('minecraft:diamond')
})
FTBQuestsKubeJSEvents.customReward(event => {
})

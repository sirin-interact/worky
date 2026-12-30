// The app pod and the WidgetKit extension compile the same activity model.
const { copyFileSync } = require('node:fs')
const { join } = require('node:path')
copyFileSync(
  join(__dirname, 'modules/worky/ios/shared/WorkStatus.swift'),
  join(__dirname, 'targets/widget/WorkStatus.swift'),
)

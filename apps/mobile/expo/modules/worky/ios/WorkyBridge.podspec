Pod::Spec.new do |s|
  s.name = 'WorkyBridge'
  s.version = '0.3.0'
  s.summary = 'Worky desktop pairing and status'
  s.author = 'Worky'
  s.license = 'AGPL-3.0-only'
  s.homepage = 'https://github.com/sirin-interact/worky'
  s.source = { git: 'https://github.com/sirin-interact/worky.git' }
  s.platforms = { :ios => '17.0' }
  s.swift_version = '5.9'
  s.static_framework = true
  s.dependency 'ExpoModulesCore'
  s.source_files = '**/*.swift'
  s.resource_bundles = {'WorkyPrivacy' => ['shared/PrivacyInfo.xcprivacy']}
end

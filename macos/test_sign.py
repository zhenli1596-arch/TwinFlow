import datetime
import hashlib
import unittest
import sign


class ProvisioningTests(unittest.TestCase):
    def setUp(self):
        self.identity = hashlib.sha1(b"example").hexdigest().upper()
        self.profile = dict(
            Platform=["OSX"], ExpirationDate=datetime.datetime(2099, 1, 1),
            ApplicationIdentifierPrefix=["PREFIX"], TeamIdentifier=["TEAM"],
            DeveloperCertificates=[b"example"],
            Entitlements={sign.APP: "PREFIX." + sign.DEFAULT_ID,
                          sign.TEAM: "TEAM", sign.HID: True,
                          "com.apple.security.get-task-allow": True})

    def test_minimum_claims(self):
        signer, claims = sign.validate(self.profile, sign.DEFAULT_ID, {self.identity})
        self.assertEqual(self.identity, signer)
        self.assertEqual(set(claims), {sign.APP, sign.TEAM, sign.HID})

    def test_invalid_profile(self):
        for update in [dict(Platform=["iOS"]), dict(ExpirationDate=datetime.datetime(2000, 1, 1)),
                       dict(ApplicationIdentifierPrefix=["OTHER"]), dict(TeamIdentifier=["OTHER"]),
                       dict(DeveloperCertificates=[]), dict(Entitlements={sign.HID: False}),
                       dict(Entitlements={"com.apple.developer.driverkit.family.hid.virtual.device": True})]:
            with self.subTest(update=update), self.assertRaises(ValueError):
                sign.validate({**self.profile, **update}, sign.DEFAULT_ID, {self.identity})

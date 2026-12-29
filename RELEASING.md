# Releasing

A release starts with a tag: pushing `vX.Y.Z` runs the [Release workflow](.github/workflows/release.yml), which builds the binaries and packages, signs them and publishes them on GitHub.

## Once: the secrets of the repository

You need admin rights on the repository, and `gh` logged in (`gh auth login`).

| Secret | Used by | Without it |
| --- | --- | --- |
| `GPG_PRIVATE_KEY`, `GPG_PASSPHRASE` | Release workflow: signs the checksums, the `.deb` and the `.rpm` | The release fails; nothing is published |
| `SONAR_TOKEN` | CI: analysis on SonarQube Cloud | CI skips the analysis |

`GITHUB_TOKEN` needs no action: GitHub makes it for every run.

### The GPG key

1. On a machine you trust, in a clone of the repository, run:

   ```bash
   packaging/create-signing-key.sh
   ```

   It asks you to confirm the repository and to choose a passphrase of at least 16 characters. Then it makes the key in a keyring of its own, sets both secrets, and writes the public key to `packaging/signing-key.asc`.

2. Move `~/sidera-lxd-plugin-packaging-key` to offline storage, and put the passphrase in your password manager. The directory holds the private key and its revocation certificate. GitHub does not show secrets again, so these are the only copies you can read.

3. Commit `packaging/signing-key.asc` to `main` through a pull request. The release fails if this file is missing or belongs to another key.

4. Publish the fingerprint, which the script prints, in a place other than this repository, such as your GitHub profile. Users can then check that the key is yours.

The key expires after 3 years. The script prints the commands that extend it.

If the script stops after it made the key, for example because `gh` failed, do not run it again. Set the secrets from the backup; `gh` asks for the passphrase:

```bash
gh secret set GPG_PRIVATE_KEY --repo dihedron/sidera-lxd-plugin < ~/sidera-lxd-plugin-packaging-key/private-key.asc
gh secret set GPG_PASSPHRASE --repo dihedron/sidera-lxd-plugin
```

### The SonarQube Cloud token

1. Log in to [sonarcloud.io](https://sonarcloud.io) with GitHub, and import the repository `dihedron/sidera-lxd-plugin` into the organization `dihedron`. The project key must be `dihedron_sidera-lxd-plugin`, as in `sonar-project.properties`.
2. In the project, under **Administration > Analysis Method**, turn **Automatic Analysis** off. CI does the analysis, and SonarQube Cloud refuses to have both.
3. Under **My Account > Security**, generate a token and copy it. It is shown once.
4. Set the secret; `gh` asks for the value, so that it does not end up in the history of your shell:

   ```bash
   gh secret set SONAR_TOKEN --repo dihedron/sidera-lxd-plugin
   ```

5. Run CI again on `main` and check that the step "Analyse with SonarQube Cloud" ran:

   ```bash
   gh workflow run ci.yml --ref main
   ```

### Check

```bash
gh secret list --repo dihedron/sidera-lxd-plugin   # GPG_PASSPHRASE, GPG_PRIVATE_KEY, SONAR_TOKEN
```

## Every release

1. Update the Status section of `README.md`: the version, the sidera versions it works with, what is new, what to do before upgrading, and the known limits. Merge it to `main`.
2. Check the build without publishing: `make snapshot`. The result is in `dist/`.
3. Check that CI is green on the commit you are about to tag, and that you are on it:

   ```bash
   git switch main && git pull --ff-only && git status
   ```

4. Tag it. `make release-patch` raises the last number of the latest tag, and pushes the new tag at once; with no tag yet, it makes `v0.0.1`. `release-minor` and `release-major` raise the others. The binaries take their version from the tag.

   ```bash
   make release-patch    # or release-minor, release-major
   ```

5. Follow the workflow, then check the result as in "Verify a release" in the [README](README.md#verify-a-release):

   ```bash
   gh run watch "$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')"
   ```

If the workflow fails before it publishes, fix the cause on `main`, delete the tag and tag again. Never move the tag of a published release: make a new patch release.

```bash
git push origin :refs/tags/v0.0.1 && git tag -d v0.0.1
```

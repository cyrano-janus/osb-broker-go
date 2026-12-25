package definition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Die Waechter fuer seaweedfs-s3 halten fest, was der Probelauf am
// seaweedfs-operator 1.0.48 ergeben hat: der Zugang (S3Credentials) legt das
// Secret selbst an, und Bucket, Identitaet und Zugang muessen genau
// zusammenpassen - sonst provisioniert die Instanz und der Bind liefert
// Schluessel, die der Bucket nicht annimmt.

const seaweedInstance = "inst-s3-1"

type seaweedDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		ReclaimPolicy string `yaml:"reclaimPolicy"`
		SeaweedRef    struct {
			Name string `yaml:"name"`
		} `yaml:"seaweedRef"`
		ClusterRef struct {
			Name string `yaml:"name"`
		} `yaml:"clusterRef"`
		AnonymousRead *bool `yaml:"anonymousRead"`
		Quota         struct {
			Size string `yaml:"size"`
		} `yaml:"quota"`
		Access []struct {
			User    string   `yaml:"user"`
			Actions []string `yaml:"actions"`
		} `yaml:"access"`
		IdentityRef struct {
			Name string `yaml:"name"`
		} `yaml:"identityRef"`
		SecretRef struct {
			Name           string `yaml:"name"`
			AccessKeyField string `yaml:"accessKeyField"`
			SecretKeyField string `yaml:"secretKeyField"`
		} `yaml:"secretRef"`
	} `yaml:"spec"`
}

func seaweedPlan(t *testing.T, sd *ServiceDefinition, name string) Plan {
	t.Helper()
	for _, p := range sd.Spec.Offering.Plans {
		if p.Name == name {
			return p
		}
	}
	require.FailNow(t, "Plan fehlt", "seaweedfs-s3 hat keinen Plan %q", name)
	return Plan{}
}

func renderSeaweed(t *testing.T, plan string) map[string]seaweedDoc {
	t.Helper()
	return renderSeaweedWith(t, plan, nil)
}

func renderSeaweedWith(t *testing.T, plan string, user map[string]interface{}) map[string]seaweedDoc {
	t.Helper()
	sd := loadShippedDefinition(t, "seaweedfs-s3")
	out, err := RenderProvision(sd, seaweedInstance, seaweedPlan(t, sd, plan).Params, user)
	require.NoError(t, err)
	docs := map[string]seaweedDoc{}
	for _, d := range SplitManifests(out) {
		var doc seaweedDoc
		require.NoError(t, yaml.Unmarshal([]byte(d), &doc), d)
		_, doppelt := docs[doc.Kind]
		require.False(t, doppelt, "%s kommt zweimal vor", doc.Kind)
		docs[doc.Kind] = doc
	}
	return docs
}

func TestSeaweedFS_ProvisionLegtIdentitaetBucketUndZugangAn(t *testing.T) {
	safe := SanitizeInstanceName(seaweedInstance)
	for _, plan := range []string{"standard", "standard-retain"} {
		t.Run(plan, func(t *testing.T) {
			docs := renderSeaweed(t, plan)
			require.Len(t, docs, 3)

			id, bucket, zugang := docs["S3Identity"], docs["Bucket"], docs["S3Credentials"]
			for kind, d := range docs {
				assert.Equal(t, safe, d.Metadata.Name, "%s muss safeName tragen", kind)
			}
			// Alle drei haengen am selben SeaweedFS der Plattform.
			assert.Equal(t, "osb-seaweedfs", id.Spec.SeaweedRef.Name)
			assert.Equal(t, "osb-seaweedfs", bucket.Spec.ClusterRef.Name)
			assert.Equal(t, "osb-seaweedfs", zugang.Spec.SeaweedRef.Name)

			// Der Bucket erlaubt genau der eigenen Identitaet den Zugriff,
			// und niemandem anonym.
			require.NotNil(t, bucket.Spec.AnonymousRead)
			assert.False(t, *bucket.Spec.AnonymousRead)
			require.Len(t, bucket.Spec.Access, 1)
			assert.Equal(t, safe, bucket.Spec.Access[0].User)
			assert.ElementsMatch(t, []string{"Read", "Write", "List"}, bucket.Spec.Access[0].Actions)

			// Der Zugang gehoert zur eigenen Identitaet.
			assert.Equal(t, safe, zugang.Spec.IdentityRef.Name)
		})
	}
}

// Das Secret, das der Bind liest, ist das, das der Zugang anlegt - mit den
// Schluesseln, die das Mapping erwartet.
func TestSeaweedFS_BindLiestDasSecretDesZugangs(t *testing.T) {
	sd := loadShippedDefinition(t, "seaweedfs-s3")
	zugang := renderSeaweed(t, "standard")["S3Credentials"]

	name, err := RenderSecretName(sd, seaweedInstance)
	require.NoError(t, err)
	assert.Equal(t, zugang.Spec.SecretRef.Name, name)

	from := map[string]bool{}
	for _, m := range sd.Spec.Bind.Mapping {
		if m.From != "" {
			from[m.From] = true
		}
	}
	assert.True(t, from[zugang.Spec.SecretRef.AccessKeyField], "accessKeyField fehlt im Mapping")
	assert.True(t, from[zugang.Spec.SecretRef.SecretKeyField], "secretKeyField fehlt im Mapping")
}

func TestSeaweedFS_BindLiefertGenauDieS3Felder(t *testing.T) {
	sd := loadShippedDefinition(t, "seaweedfs-s3")
	creds, err := shapeCredentials(&sd.Spec.Bind,
		map[string][]byte{"accessKey": []byte("AK"), "secretKey": []byte("SK")},
		map[string]string{"bucket": "osb-b", "filer": "osb-seaweedfs-filer", "namespace": "osb-instances"})
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{
		"accessKey": "AK",
		"secretKey": "SK",
		"bucket":    "osb-b",
		"endpoint":  "http://osb-seaweedfs-filer.osb-instances.svc:8333",
		// type und provider setzt der Broker nach der Service Binding
		// Specification aus spec.bind.
		"type":     "s3",
		"provider": "seaweedfs",
	}, creds)
}

// Der Plan mit "Daten bleiben" muss das auch tun - im Broker und im
// SeaweedFS. Der Standardplan raeumt ab.
func TestSeaweedFS_LoeschschutzJePlan(t *testing.T) {
	sd := loadShippedDefinition(t, "seaweedfs-s3")
	cases := map[string]struct {
		retain bool
		policy string
	}{
		"standard":        {false, "Delete"},
		"standard-retain": {true, "Retain"},
	}
	for plan, want := range cases {
		t.Run(plan, func(t *testing.T) {
			assert.Equal(t, want.retain, seaweedPlan(t, sd, plan).RetainOnDeprovision)
			for kind, d := range renderSeaweed(t, plan) {
				assert.Equal(t, want.policy, d.Spec.ReclaimPolicy, "%s.spec.reclaimPolicy", kind)
			}
		})
	}
}

// Das Kontingent ist die einzige Groesse, die ein Bucket im gemeinsamen
// SeaweedFS hat - ohne es koennte eine Instanz die Platte aller fuellen.
func TestSeaweedFS_KontingentJePlanUndVomBenutzer(t *testing.T) {
	sd := loadShippedDefinition(t, "seaweedfs-s3")
	for _, plan := range []string{"standard", "standard-retain"} {
		t.Run(plan, func(t *testing.T) {
			assert.Equal(t, "1Gi", renderSeaweed(t, plan)["Bucket"].Spec.Quota.Size)
			assert.Equal(t, "5Gi",
				renderSeaweedWith(t, plan, map[string]interface{}{"quota": "5Gi"})["Bucket"].Spec.Quota.Size)

			p := seaweedPlan(t, sd, plan)
			assert.Equal(t, []string{"quota"}, p.AllowedParameters)
			require.NoError(t, ValidatePlanParams(&p, map[string]interface{}{"quota": "10Gi"}))
			assert.Error(t, ValidatePlanParams(&p, map[string]interface{}{"quota": "11Gi"}),
				"ueber 10Gi muss abgelehnt werden")
		})
	}
}

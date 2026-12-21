package signin

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	cognito "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

// ErrHasPassword means the person chose a password already, so a new invitation
// would do nothing. They can use "forgot password", or start over.
var ErrHasPassword = errors.New("signin: this person has a password")

// Invites has Amazon Cognito send someone a first password by email. We never see it.
type Invites struct {
	API             *cognito.Client
	Password, Coded string // the two pools; the second always asks for a code as well
}

func (i *Invites) Invite(ctx context.Context, email string, code, startOver bool) error {
	pool := i.Password
	if code {
		pool = i.Coded
	}
	if startOver { // also for a lost phone: nothing of the old password or app stays
		_, err := i.API.AdminDeleteUser(ctx, &cognito.AdminDeleteUserInput{UserPoolId: &pool, Username: &email})
		var gone *types.UserNotFoundException
		if err != nil && !errors.As(err, &gone) {
			return errors.New("signin: the old password could not be removed")
		}
	}
	ask := &cognito.AdminCreateUserInput{UserPoolId: &pool, Username: &email, DesiredDeliveryMediums: []types.DeliveryMediumType{types.DeliveryMediumTypeEmail},
		UserAttributes: []types.AttributeType{{Name: aws.String("email"), Value: &email}, {Name: aws.String("email_verified"), Value: aws.String("true")}}}
	_, err := i.API.AdminCreateUser(ctx, ask)
	var there *types.UsernameExistsException
	if errors.As(err, &there) {
		ask.MessageAction = types.MessageActionTypeResend
		_, err = i.API.AdminCreateUser(ctx, ask)
		var chosen *types.UnsupportedUserStateException
		if errors.As(err, &chosen) {
			return ErrHasPassword
		}
	}
	if err != nil {
		return errors.New("signin: the invitation could not be sent") // the reason could name the address
	}
	return nil
}
